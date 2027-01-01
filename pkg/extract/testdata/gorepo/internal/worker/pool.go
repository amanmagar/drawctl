package worker

import (
	"net"
	"net/http"
	"os"
)

// JobRunner executes queued background jobs.
type JobRunner interface {
	Enqueue(id string) error
	Stop() error
}

type Pool struct{}

func NewPool() *Pool {
	return &Pool{}
}

func (p *Pool) Run() {
	_, _ = os.LookupEnv("WORKER_API_TOKEN")
	go func() {
		_, _ = http.NewRequest("POST", "https://hooks.acme.internal:8443/events", nil)
		_, _ = net.Dial("tcp", "redis.internal:6379")
	}()
}
