package grpcapi

import (
	"net"

	"github.com/quic-go/quic-go"
	"google.golang.org/grpc"
)

func StartServer() {
	_, _ = net.Listen("tcp", ":9090")
	_ = grpc.NewServer()
	_, _ = quic.ListenAddr(":4433", nil, nil)
	_, _ = grpc.Dial("auth.internal:50051")
}
