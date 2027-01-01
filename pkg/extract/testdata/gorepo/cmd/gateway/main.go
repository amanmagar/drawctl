package main

import (
	"net/http"
	"os"

	"github.com/acme/gorepo/internal/grpcapi"
	"github.com/acme/gorepo/internal/worker"
)

func main() {
	_ = os.Getenv("GATEWAY_JWT_SECRET")
	pool := worker.NewPool()
	go pool.Run()
	grpcapi.StartServer()
	_ = http.ListenAndServe(":8080", nil)
}
