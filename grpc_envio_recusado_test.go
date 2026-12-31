package syncz_test

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	syncz "github.com/hub-now/syncz-go"
	synczv1 "github.com/hub-now/syncz-go/synczv1"
)

// Tarefa 1403: envio recusado pelo servidor nunca pode voltar como "duplicada com sucesso" (erro nil).
// Os textos e códigos abaixo são os que o servidor devolve hoje: qualquer KindConflict sai como AlreadyExists.
type mockEnvioRecusadoServer struct {
	synczv1.UnimplementedSyncZapServer
}

func (mockEnvioRecusadoServer) SendMessage(_ context.Context, req *synczv1.SendMessageRequest) (*synczv1.SendMessageResponse, error) {
	switch req.GetText() {
	case "nao-conectada":
		return nil, status.Error(codes.AlreadyExists, "instancia nao esta conectada")
	case "conteudo-diferente":
		return nil, status.Error(codes.AlreadyExists, "idempotency_key ja usada com outro conteudo")
	case "duplicata-real":
		return &synczv1.SendMessageResponse{MessageId: "msg-real-1", Status: "duplicate"}, nil
	}
	return &synczv1.SendMessageResponse{MessageId: "msg-nova", Status: "accepted"}, nil
}

func (mockEnvioRecusadoServer) SendMedia(stream synczv1.SyncZap_SendMediaServer) error {
	var caption string
	for {
		quadro, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if m := quadro.GetMetadata(); m != nil {
			caption = m.GetCaption()
		}
	}
	switch caption {
	case "nao-conectada":
		return status.Error(codes.AlreadyExists, "instancia nao esta conectada")
	case "conteudo-diferente":
		return status.Error(codes.AlreadyExists, "idempotency_key ja usada com outro conteudo")
	case "duplicata-real":
		return stream.SendAndClose(&synczv1.SendMessageResponse{MessageId: "midia-real-1", Status: "duplicate"})
	}
	return stream.SendAndClose(&synczv1.SendMessageResponse{MessageId: "midia-nova", Status: "accepted"})
}

func clienteEnvioRecusado(t *testing.T) syncz.Cliente {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	s := grpc.NewServer()
	synczv1.RegisterSyncZapServer(s, mockEnvioRecusadoServer{})
	go func() { _ = s.Serve(lis) }()
	t.Cleanup(s.Stop)

	conn, err := grpc.Dial("bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithInsecure(),
	)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	return syncz.NovoClienteGRPCComConn(conn, conn.Close)
}

func TestEnviarRecusadoNaoVolraComoDuplicadaComSucesso(t *testing.T) {
	cli := clienteEnvioRecusado(t)
	defer cli.Fechar()
	ctx := context.Background()

	casos := []struct {
		nome     string
		texto    string
		mensagem string
	}{
		{"instancia nao conectada", "nao-conectada", "instancia nao esta conectada"},
		{"idempotency_key com outro conteudo", "conteudo-diferente", "idempotency_key ja usada com outro conteudo"},
	}
	for _, c := range casos {
		t.Run("Enviar/"+c.nome, func(t *testing.T) {
			rec, err := cli.Enviar(ctx, syncz.EntradaEnvio{InstanciaID: "inst-1", Para: "5511999999999", Texto: c.texto, ChaveIdempotencia: "k-" + c.texto})
			if err == nil {
				t.Fatalf("envio recusado saiu como sucesso: %+v", rec)
			}
			if !errors.Is(err, syncz.ErrConflito) {
				t.Fatalf("quer ErrConflito, veio %v", err)
			}
			if !strings.Contains(err.Error(), c.mensagem) {
				t.Fatalf("a mensagem do servidor se perdeu: %v", err)
			}
			if rec.Duplicada {
				t.Fatalf("Recibo marcado como Duplicada num envio recusado: %+v", rec)
			}
		})
		t.Run("EnviarMidia/"+c.nome, func(t *testing.T) {
			rec, err := cli.EnviarMidia(ctx, syncz.EntradaEnvioMidia{InstanciaID: "inst-1", Para: "5511999999999", MimeType: "image/png", NomeArquivo: "a.png", Conteudo: []byte("x"), Legenda: c.texto, ChaveIdempotencia: "k-m-" + c.texto})
			if err == nil {
				t.Fatalf("mídia recusada saiu como sucesso: %+v", rec)
			}
			if !errors.Is(err, syncz.ErrConflito) {
				t.Fatalf("quer ErrConflito, veio %v", err)
			}
			if rec.Duplicada {
				t.Fatalf("Recibo marcado como Duplicada numa mídia recusada: %+v", rec)
			}
		})
	}
}

func TestDuplicataRealContinuaSendoReciboDuplicada(t *testing.T) {
	cli := clienteEnvioRecusado(t)
	defer cli.Fechar()
	ctx := context.Background()

	rec, err := cli.Enviar(ctx, syncz.EntradaEnvio{InstanciaID: "inst-1", Para: "5511999999999", Texto: "duplicata-real", ChaveIdempotencia: "k-dup"})
	if err != nil {
		t.Fatalf("duplicata real não pode virar erro: %v", err)
	}
	if !rec.Duplicada || rec.MensagemID != "msg-real-1" {
		t.Fatalf("duplicata real deve ser Recibo Duplicada com o id original: %+v", rec)
	}

	rec, err = cli.EnviarMidia(ctx, syncz.EntradaEnvioMidia{InstanciaID: "inst-1", Para: "5511999999999", MimeType: "image/png", NomeArquivo: "a.png", Conteudo: []byte("x"), Legenda: "duplicata-real", ChaveIdempotencia: "k-dup-m"})
	if err != nil {
		t.Fatalf("duplicata real de mídia não pode virar erro: %v", err)
	}
	if !rec.Duplicada || rec.MensagemID != "midia-real-1" {
		t.Fatalf("duplicata real de mídia deve ser Recibo Duplicada: %+v", rec)
	}
}
