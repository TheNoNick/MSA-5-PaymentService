package main

import (
	"context"
	"log"
	"time"

	"github.com/camunda/zeebe/clients/go/v8/pkg/zbc"
)

// checkEmulator эмулирует асинхронные проверки.
// В целевой архитектуре воркер публикует запрос в Kafka (fraud-check.requests,
// compliance-check.requests), сервис проверки отвечает в топик результатов,
// а оркестратор читает результат и публикует сообщение в Zeebe.
// Здесь вместо Kafka и сервисов проверок — горутина с задержкой.
type checkEmulator struct {
	client zbc.Client
}

const messageTTL = 10 * time.Minute

func (e *checkEmulator) requestFraudCheck(p payment) (map[string]any, error) {
	log.Printf("payment [%s]: fraud check requested", p.ID)

	decision := "ALLOW"
	switch p.Scenario {
	case "fraud-deny":
		decision = "DENY"
	case "manual-review":
		decision = "MANUAL_REVIEW"
	case "fraud-timeout":
		log.Printf("payment [%s]: fraud check will not answer, cut-off expected", p.ID)
		return nil, nil
	}
	go e.publishResult(p.ID, "fraud-check-result", "fraudDecision", decision, 2*time.Second)
	return nil, nil
}

func (e *checkEmulator) requestComplianceCheck(p payment) (map[string]any, error) {
	log.Printf("payment [%s]: compliance check requested", p.ID)

	decision := "ALLOW"
	if p.Scenario == "compliance-deny" {
		decision = "DENY"
	}
	// Compliance отвечает дольше антифрода: видно, что проверки идут параллельно.
	go e.publishResult(p.ID, "compliance-check-result", "complianceDecision", decision, 5*time.Second)
	return nil, nil
}

// publishResult передаёт результат проверки в процесс сообщением с ключом paymentId.
// TTL нужен, если результат пришёл раньше, чем процесс начал его ждать.
func (e *checkEmulator) publishResult(paymentID, message, variable, decision string, delay time.Duration) {
	time.Sleep(delay)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd, err := e.client.NewPublishMessageCommand().
		MessageName(message).
		CorrelationKey(paymentID).
		TimeToLive(messageTTL).
		MessageId(message + ":" + paymentID). // повторная публикация того же результата отбрасывается
		VariablesFromMap(map[string]any{variable: decision})
	if err == nil {
		_, err = cmd.Send(ctx)
	}
	if err != nil {
		log.Printf("payment [%s]: cannot publish message [%s]: %v", paymentID, message, err)
		return
	}
	log.Printf("payment [%s]: published message [%s] with %s=%s", paymentID, message, variable, decision)
}
