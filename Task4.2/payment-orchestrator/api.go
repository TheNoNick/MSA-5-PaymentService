package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/camunda/zeebe/clients/go/v8/pkg/zbc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	startMessage    = "payment-requested"
	startMessageTTL = 24 * time.Hour // окно, в котором повтор команды запуска отбрасывается
)

// Сценарии эмуляции: какой ответ вернут банк и проверки для этого платежа.
var scenarios = map[string]string{
	"success":              "все проверки разрешают, перевод проходит",
	"fraud-deny":           "антифрод запрещает",
	"manual-review":        "антифрод отправляет на ручную проверку в Tasklist",
	"compliance-deny":      "compliance запрещает",
	"fraud-timeout":        "антифрод не отвечает, срабатывает cut-off",
	"debit-declined":       "банк отказывает в списании",
	"transfer-rejected":    "банк контрагента окончательно отказывает в переводе",
	"transfer-unavailable": "банк контрагента недоступен, ретраи исчерпаны — инцидент",
}

type API struct {
	client              zbc.Client
	checkCutoff         string
	manualReviewTimeout string
}

type createPaymentRequest struct {
	PaymentID string  `json:"paymentId"` // необязателен: повтор с тем же id эмулирует повторную доставку из outbox
	Amount    float64 `json:"amount"`
	Scenario  string  `json:"scenario"`
}

func (a *API) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /payments", a.createPayment)
	mux.HandleFunc("GET /scenarios", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, scenarios)
	})
	return mux
}

// createPayment запускает процесс платежа сообщением payment-requested.
// messageId = paymentId: пока сообщение живёт (TTL), повтор той же команды
// (повторная доставка из outbox) Zeebe отбрасывает, второй экземпляр не создаётся.
func (a *API) createPayment(w http.ResponseWriter, r *http.Request) {
	var req createPaymentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if req.Scenario == "" {
		req.Scenario = "success"
	}
	if _, ok := scenarios[req.Scenario]; !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown scenario", "scenarios": scenarios})
		return
	}
	if req.Amount <= 0 {
		req.Amount = 1000
	}
	paymentID := req.PaymentID
	if paymentID == "" {
		paymentID = newID()
	}

	cmd, err := a.client.NewPublishMessageCommand().
		MessageName(startMessage).
		CorrelationKey(paymentID).
		TimeToLive(startMessageTTL).
		MessageId(paymentID).
		VariablesFromMap(map[string]any{
			"paymentId":           paymentID,
			"amount":              req.Amount,
			"scenario":            req.Scenario,
			"checkCutoff":         a.checkCutoff,
			"manualReviewTimeout": a.manualReviewTimeout,
		})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if _, err = cmd.Send(ctx); err != nil {
		if status.Code(err) == codes.AlreadyExists {
			log.Printf("duplicate start command for payment [%s] ignored", paymentID)
			writeJSON(w, http.StatusOK, map[string]any{"paymentId": paymentID, "duplicate": true})
			return
		}
		log.Printf("cannot start process for payment [%s]: %v", paymentID, err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}

	log.Printf("start command for payment [%s] accepted, scenario [%s]", paymentID, req.Scenario)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"paymentId": paymentID,
		"scenario":  req.Scenario,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
