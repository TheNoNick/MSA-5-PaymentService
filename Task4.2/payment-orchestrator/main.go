// Payment Orchestrator — прототип оркестратора Saga платежа на Camunda 8 (Zeebe).
package main

import (
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/camunda/zeebe/clients/go/v8/pkg/zbc"
)

func main() {
	gateway := env("ZEEBE_ADDRESS", "localhost:26500")

	client, err := zbc.NewClient(&zbc.ClientConfig{
		GatewayAddress:         gateway,
		UsePlaintextConnection: true,
	})
	if err != nil {
		log.Fatalf("cannot create zeebe client: %v", err)
	}
	defer client.Close()
	log.Printf("connected to zeebe gateway [%s]", gateway)

	workers := startWorkers(client)
	defer func() {
		for _, w := range workers {
			w.Close()
		}
	}()

	api := &API{
		client:              client,
		checkCutoff:         env("CHECK_CUTOFF", "PT30S"),
		manualReviewTimeout: env("MANUAL_REVIEW_TIMEOUT", "PT20M"),
	}
	go func() {
		addr := ":" + env("PORT", "3000")
		log.Printf("http api listening on [%s]", addr)
		if err := http.ListenAndServe(addr, api.routes()); err != nil {
			log.Fatalf("http server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Printf("shutting down")
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
