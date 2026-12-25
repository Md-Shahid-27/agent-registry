// Command registryctl invokes one agents.v1.AgentRegistry RPC with protobuf JSON on stdin.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Md-Shahid-27/agent-registry/internal/transport/socket"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

const (
	// Matches default server.max_recv_msg_bytes (128 KiB).
	maxRequestBytes  = 131072
	maxResponseBytes = 16 << 20
	callTimeout      = 5 * time.Second
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func usage(w io.Writer, service protoreflect.ServiceDescriptor) {
	_, _ = fmt.Fprintln(w, "registryctl METHOD < request.json")
	for i := 0; i < service.Methods().Len(); i++ {
		_, _ = fmt.Fprintln(w, service.Methods().Get(i).Name())
	}
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	service := api.File_registry_api_registry_proto.Services().ByName("AgentRegistry")
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		usage(stdout, service)
		return nil
	}
	if len(args) != 1 {
		usage(os.Stderr, service)
		return fmt.Errorf("expected exactly one method name")
	}
	method := service.Methods().ByName(protoreflect.Name(args[0]))
	if method == nil {
		return fmt.Errorf("unknown registry method: %s", args[0])
	}
	path, err := socket.ResolvePath("")
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, maxRequestBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxRequestBytes {
		return fmt.Errorf("request exceeds %d bytes", maxRequestBytes)
	}
	request := dynamicpb.NewMessage(method.Input())
	if err = protojson.Unmarshal(raw, request); err != nil {
		return fmt.Errorf("invalid request JSON: %w", err)
	}
	response := dynamicpb.NewMessage(method.Output())
	conn, err := grpc.NewClient("unix://"+path, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	rpc := "/" + string(service.FullName()) + "/" + string(method.Name())
	if err = conn.Invoke(ctx, rpc, request, response, grpc.MaxCallRecvMsgSize(maxResponseBytes)); err != nil {
		if st, ok := status.FromError(err); ok {
			return fmt.Errorf("%s: %s", st.Code(), st.Message())
		}
		return err
	}
	out, err := (protojson.MarshalOptions{UseProtoNames: true, Indent: "  "}).Marshal(response)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(out))
	return err
}
