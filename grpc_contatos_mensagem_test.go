package syncz_test

import (
	"context"
	"errors"
	"net"
	"reflect"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	syncz "github.com/hub-now/syncz-go"
	synczv1 "github.com/hub-now/syncz-go/synczv1"
)

// Tarefa 1308: ListarContatos, ApagarMensagem e EditarMensagem chamam as rpcs no transporte gRPC.
type mockContatosMensagemServer struct {
	synczv1.UnimplementedSyncZapServer
	recebido proto.Message
}

func (m *mockContatosMensagemServer) ListContacts(_ context.Context, req *synczv1.ListContactsRequest) (*synczv1.ListContactsResponse, error) {
	m.recebido = req
	switch req.GetQ() {
	case "sem-escopo":
		return nil, status.Error(codes.PermissionDenied, "escopo_negado")
	case "sumiu":
		return nil, status.Error(codes.NotFound, "instancia nao encontrada")
	}
	return &synczv1.ListContactsResponse{Contacts: []*synczv1.Contact{
		{Jid: "j@s.whatsapp.net", Phone: "5511", Name: "Ana", PushName: "Aninha", BusinessName: "Ana ME"},
	}}, nil
}

func (m *mockContatosMensagemServer) RevokeMessage(_ context.Context, req *synczv1.RevokeMessageRequest) (*synczv1.MessageActionResponse, error) {
	m.recebido = req
	if req.GetMessageId() == "velha" {
		return nil, status.Error(codes.FailedPrecondition, "prazo para apagar vencido")
	}
	return &synczv1.MessageActionResponse{MessageId: req.GetMessageId(), ChatJid: req.GetChatJid(), Action: "revoked"}, nil
}

func (m *mockContatosMensagemServer) EditMessage(_ context.Context, req *synczv1.EditMessageRequest) (*synczv1.MessageActionResponse, error) {
	m.recebido = req
	return &synczv1.MessageActionResponse{MessageId: req.GetMessageId(), ChatJid: req.GetChatJid(), Action: "edited", Status: "accepted", OpId: "op-1"}, nil
}

func TestContatosEMensagem_GRPCChamaAsRPCs(t *testing.T) {
	mock := &mockContatosMensagemServer{}
	lis := bufconn.Listen(1024 * 1024)
	s := grpc.NewServer()
	synczv1.RegisterSyncZapServer(s, mock)
	go func() { _ = s.Serve(lis) }()
	t.Cleanup(s.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	cli := syncz.NovoClienteGRPCComConn(conn, conn.Close)
	t.Cleanup(func() { _ = cli.Fechar() })
	ctx := context.Background()
	quer := func(req proto.Message) {
		t.Helper()
		if !proto.Equal(mock.recebido, req) {
			t.Errorf("requisicao: quer %v, veio %v", req, mock.recebido)
		}
	}

	contatos, err := cli.ListarContatos(ctx, syncz.EntradaListarContatos{InstanciaID: "i", Busca: "ana", Limite: 7})
	if err != nil {
		t.Fatalf("ListarContatos: %v", err)
	}
	quer(&synczv1.ListContactsRequest{InstanceId: "i", Q: "ana", Limit: 7})
	esperado := []syncz.Contato{{JID: "j@s.whatsapp.net", Telefone: "5511", Nome: "Ana", NomePerfil: "Aninha", NomeComercial: "Ana ME"}}
	if !reflect.DeepEqual(contatos, esperado) {
		t.Errorf("contatos: %+v", contatos)
	}
	// CA-07: os erros do ListarContatos chegam tipados pelo transporte gRPC, como nos demais métodos.
	if _, err := cli.ListarContatos(ctx, syncz.EntradaListarContatos{InstanciaID: "i", Busca: "sem-escopo"}); !errors.Is(err, syncz.ErrSemPermissao) {
		t.Errorf("sem escopo: quer ErrSemPermissao, veio %v", err)
	}
	if _, err := cli.ListarContatos(ctx, syncz.EntradaListarContatos{InstanciaID: "i", Busca: "sumiu"}); !errors.Is(err, syncz.ErrNaoEncontrado) {
		t.Errorf("instancia sumida: quer ErrNaoEncontrado, veio %v", err)
	}

	res, err := cli.ApagarMensagem(ctx, syncz.EntradaApagarMensagem{InstanciaID: "i", ChatJID: "c", MensagemID: "m"})
	if err != nil {
		t.Fatalf("ApagarMensagem: %v", err)
	}
	apagou, ok := mock.recebido.(*synczv1.RevokeMessageRequest)
	if !ok || apagou.GetInstanceId() != "i" || apagou.GetChatJid() != "c" || apagou.GetMessageId() != "m" ||
		!apagou.GetWait() || apagou.GetWaitTimeoutMs() <= 0 {
		t.Errorf("requisicao de apagar: %v", mock.recebido)
	}
	if res != (syncz.ResultadoAcaoMensagem{MensagemID: "m", ChatJID: "c", Acao: "revoked"}) {
		t.Errorf("apagar: %+v", res)
	}

	res, err = cli.EditarMensagem(ctx, syncz.EntradaEditarMensagem{InstanciaID: "i", ChatJID: "c", MensagemID: "m", Texto: "novo",
		EsperaSincrona: syncz.EsperaSincrona{Assincrono: true}})
	if err != nil {
		t.Fatalf("EditarMensagem: %v", err)
	}
	quer(&synczv1.EditMessageRequest{InstanceId: "i", ChatJid: "c", MessageId: "m", Text: "novo"})
	if res != (syncz.ResultadoAcaoMensagem{MensagemID: "m", ChatJID: "c", Acao: "edited", Aceita: true, OperacaoID: "op-1"}) {
		t.Errorf("editar: %+v", res)
	}

	if _, err := cli.ApagarMensagem(ctx, syncz.EntradaApagarMensagem{InstanciaID: "i", ChatJID: "c", MensagemID: "velha"}); !errors.Is(err, syncz.ErrConflito) {
		t.Errorf("recusa: quer ErrConflito, veio %v", err)
	}

	mock.recebido = nil
	if _, err := cli.EditarMensagem(ctx, syncz.EntradaEditarMensagem{InstanciaID: "i", ChatJID: "c", MensagemID: "m", Texto: " "}); !errors.Is(err, syncz.ErrInvalido) {
		t.Errorf("texto vazio: quer ErrInvalido, veio %v", err)
	}
	if mock.recebido != nil {
		t.Error("entrada invalida chegou ao servidor")
	}
}
