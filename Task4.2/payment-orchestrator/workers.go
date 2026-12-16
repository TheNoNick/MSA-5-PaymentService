package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/camunda/zeebe/clients/go/v8/pkg/entities"
	"github.com/camunda/zeebe/clients/go/v8/pkg/worker"
	"github.com/camunda/zeebe/clients/go/v8/pkg/zbc"
)

const workerName = "payment-orchestrator"

// bpmnError — бизнес-отказ: процесс уходит по граничному событию ошибки, ретраев нет.
type bpmnError struct {
	code, message string
}

func (e *bpmnError) Error() string { return e.code + ": " + e.message }

type payment struct {
	ID       string  `json:"paymentId"`
	Amount   float64 `json:"amount"`
	Scenario string  `json:"scenario"`
	// Параметры конкретного шага из ioMapping.
	Status       string `json:"status"`
	Notification string `json:"notification"`
}

type handler func(p payment) (map[string]any, error)

// startWorkers открывает отдельный воркер на каждый тип задачи:
// медленный шаг не забирает слоты у остальных.
func startWorkers(client zbc.Client) []worker.JobWorker {
	checks := &checkEmulator{client: client}
	handlers := map[string]handler{
		"debit-customer":           debitCustomer,
		"fraud-check-request":      checks.requestFraudCheck,
		"compliance-check-request": checks.requestComplianceCheck,
		"transfer-to-merchant":     transferToMerchant,
		"complete-payment":         completePayment,
		"notify-customer":          notifyCustomer,
		"refund-customer":          refundCustomer,
		"cancel-payment":           cancelPayment,
		"notify-security":          notifySecurity,
	}

	var workers []worker.JobWorker
	for jobType, h := range handlers {
		w := client.NewJobWorker().
			JobType(jobType).
			Handler(wrap(jobType, h)).
			Name(workerName).
			MaxJobsActive(32).
			Timeout(30 * time.Second).
			FetchVariables("paymentId", "amount", "scenario", "status", "notification").
			Open()
		workers = append(workers, w)
		log.Printf("started worker [%s] for jobs of type [%s]", workerName, jobType)
	}
	return workers
}

// wrap переводит результат обработчика в команду Zeebe: complete, throw error или fail.
func wrap(jobType string, h handler) worker.JobHandler {
	return func(c worker.JobClient, job entities.Job) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var p payment
		if err := job.GetVariablesAs(&p); err != nil {
			fail(ctx, c, job, err)
			return
		}
		log.Printf("job [%d] of type [%s] received for payment [%s]", job.Key, jobType, p.ID)

		vars, err := h(p)
		var be *bpmnError
		switch {
		case errors.As(err, &be):
			_, sendErr := c.NewThrowErrorCommand().JobKey(job.Key).
				ErrorCode(be.code).ErrorMessage(be.message).Send(ctx)
			if sendErr != nil {
				log.Printf("job [%d] of type [%s]: cannot throw error: %v", job.Key, jobType, sendErr)
				return
			}
			log.Printf("job [%d] of type [%s] threw BPMN error [%s]: %s", job.Key, jobType, be.code, be.message)
		case err != nil:
			fail(ctx, c, job, err)
		default:
			cmd, err := c.NewCompleteJobCommand().JobKey(job.Key).VariablesFromMap(vars)
			if err == nil {
				_, err = cmd.Send(ctx)
			}
			if err != nil {
				log.Printf("job [%d] of type [%s]: cannot complete: %v", job.Key, jobType, err)
				return
			}
			log.Printf("job [%d] of type [%s] completed", job.Key, jobType)
		}
	}
}

// Число попыток задаётся в BPMN (zeebe:taskDefinition retries): возврат — 20, остальные шаги — 5.
var initialRetries = map[string]int32{"refund-customer": 20}

const (
	baseBackoff = 5 * time.Second
	maxBackoff  = 5 * time.Minute
)

// backoff растёт вдвое с каждой попыткой: 5 с, 10 с, 20 с… но не больше 5 минут.
func backoff(job entities.Job) time.Duration {
	initial, ok := initialRetries[job.Type]
	if !ok {
		initial = 5
	}
	d := baseBackoff
	for i := job.Retries; i < initial && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}

// fail — технический сбой: Zeebe повторит задачу с растущей паузой, после исчерпания ретраев — инцидент.
func fail(ctx context.Context, c worker.JobClient, job entities.Job, err error) {
	retries := job.Retries - 1
	_, sendErr := c.NewFailJobCommand().JobKey(job.Key).Retries(retries).
		RetryBackoff(backoff(job)).ErrorMessage(err.Error()).Send(ctx)
	if sendErr != nil {
		log.Printf("job [%d] of type [%s]: cannot fail: %v", job.Key, job.Type, sendErr)
		return
	}
	if retries == 0 {
		log.Printf("job [%d] of type [%s] failed, no retries left, incident created: %v", job.Key, job.Type, err)
		return
	}
	log.Printf("job [%d] of type [%s] failed, retries left [%d], next attempt in %s: %v", job.Key, job.Type, retries, backoff(job), err)
}

// ---------- денежные операции (в целевой архитектуре — вызовы Payment Service) ----------

func debitCustomer(p payment) (map[string]any, error) {
	if p.Scenario == "debit-declined" {
		return nil, &bpmnError{"DEBIT_DECLINED", "банк отказал в списании"}
	}
	log.Printf("payment [%s]: debited %.2f to transit account, idempotency key [%s]", p.ID, p.Amount, p.ID)
	return nil, nil
}

func transferToMerchant(p payment) (map[string]any, error) {
	switch p.Scenario {
	case "transfer-rejected":
		return nil, &bpmnError{"TRANSFER_REJECTED", "банк контрагента отказал: счёт закрыт"}
	case "transfer-unavailable":
		return nil, fmt.Errorf("банк контрагента не отвечает (тайм-аут)")
	}
	log.Printf("payment [%s]: transferred %.2f to merchant, idempotency key [%s]", p.ID, p.Amount, p.ID)
	return nil, nil
}

func refundCustomer(p payment) (map[string]any, error) {
	log.Printf("payment [%s]: refunded %.2f from transit account to customer, idempotency key [refund:%s]", p.ID, p.Amount, p.ID)
	return nil, nil
}

func completePayment(p payment) (map[string]any, error) {
	log.Printf("payment [%s]: status COMPLETED", p.ID)
	return nil, nil
}

func cancelPayment(p payment) (map[string]any, error) {
	log.Printf("payment [%s]: status %s", p.ID, p.Status)
	return nil, nil
}

// ---------- уведомления (в целевой архитектуре — Notification Service) ----------

func notifyCustomer(p payment) (map[string]any, error) {
	log.Printf("payment [%s]: customer notified, payment %s", p.ID, p.Notification)
	return nil, nil
}

func notifySecurity(p payment) (map[string]any, error) {
	log.Printf("payment [%s]: security system notified about blocked payment", p.ID)
	return nil, nil
}
