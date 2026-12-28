package syncz_test

// CA-09 (apagar-ou-editar-mensagem): ApagarMensagem e EditarMensagem no REST (200 e 202), no gRPC (ainda sem rpc) e
// no Dublê, com erros tipados.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	syncz "github.com/hub-now/syncz-go"
)

func TestApagarEEditarMensagem_REST(t *testing.T) {
	var corpoEdit map[string]any
	var caminho string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/instances/inst-1/chats/{jid}/messages/{mid}/revoke", func(w http.ResponseWriter, r *http.Request) {
		caminho = r.URL.EscapedPath()
		_ = json.NewEncoder(w).Encode(map[string]any{"message_id": r.PathValue("mid"), "chat_jid": r.PathValue("jid"), "action": "revoked"})
	})
	mux.HandleFunc("POST /api/v1/instances/inst-remota/chats/{jid}/messages/{mid}/edit", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&corpoEdit)
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"message_id": r.PathValue("mid"), "chat_jid": r.PathValue("jid"), "action": "edited", "status": "accepted", "op_id": "op-9"})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	cli, err := syncz.Novo(syncz.Opcoes{BaseURL: ts.URL, ChaveAPI: "secret-token", HTTPClient: ts.Client()})
	if err != nil {
		t.Fatalf("Novo: %v", err)
	}
	defer func() { _ = cli.Fechar() }()
	ctx := context.Background()

	r, err := cli.ApagarMensagem(ctx, syncz.EntradaApagarMensagem{InstanciaID: "inst-1", ChatJID: "5511987654321@s.whatsapp.net", MensagemID: "3EB0ABC"})
	if err != nil {
		t.Fatalf("ApagarMensagem: %v", err)
	}
	if r != (syncz.ResultadoAcaoMensagem{MensagemID: "3EB0ABC", ChatJID: "5511987654321@s.whatsapp.net", Acao: "revoked"}) {
		t.Fatalf("apagar = %+v", r)
	}
	if !strings.Contains(caminho, "/chats/5511987654321") {
		t.Fatalf("caminho = %q", caminho)
	}

	r, err = cli.EditarMensagem(ctx, syncz.EntradaEditarMensagem{InstanciaID: "inst-remota", ChatJID: "120363@g.us", MensagemID: "3EB0DEF", Texto: "corrigido"})
	if err != nil {
		t.Fatalf("EditarMensagem: %v", err)
	}
	quer := syncz.ResultadoAcaoMensagem{MensagemID: "3EB0DEF", ChatJID: "120363@g.us", Acao: "edited", Aceita: true, OperacaoID: "op-9"}
	if r != quer || corpoEdit["text"] != "corrigido" {
		t.Fatalf("editar = %+v, corpo = %v", r, corpoEdit)
	}

}

func TestApagarEEditarMensagem_RESTErros(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/instances/inst-1/chats/{jid}/messages/velha/edit", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"type":"prazo_para_editar_vencido","title":"Conflict","status":409,"detail":"prazo para editar vencido"}`))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	cli, err := syncz.Novo(syncz.Opcoes{BaseURL: ts.URL, ChaveAPI: "secret-token", HTTPClient: ts.Client()})
	if err != nil {
		t.Fatalf("Novo: %v", err)
	}
	defer func() { _ = cli.Fechar() }()
	ctx := context.Background()

	if _, err := cli.EditarMensagem(ctx, syncz.EntradaEditarMensagem{InstanciaID: "inst-1", ChatJID: "a@s.whatsapp.net", MensagemID: "velha", Texto: "x"}); !errors.Is(err, syncz.ErrConflito) {
		t.Fatalf("prazo vencido: quer ErrConflito, veio %v", err)
	}
	if _, err := cli.EditarMensagem(ctx, syncz.EntradaEditarMensagem{InstanciaID: "inst-1", ChatJID: "a@s.whatsapp.net", MensagemID: "m", Texto: "   "}); !errors.Is(err, syncz.ErrInvalido) {
		t.Fatalf("texto vazio: quer ErrInvalido, veio %v", err)
	}
	if _, err := cli.ApagarMensagem(ctx, syncz.EntradaApagarMensagem{InstanciaID: "inst-1", ChatJID: "a@s.whatsapp.net"}); !errors.Is(err, syncz.ErrInvalido) {
		t.Fatalf("sem message_id: quer ErrInvalido, veio %v", err)
	}
}

func TestApagarEEditarMensagem_GRPCAindaSemRPC(t *testing.T) {
	grpc := syncz.NovoClienteGRPCComConn(nil, func() error { return nil })
	ctx := context.Background()
	if _, err := grpc.ApagarMensagem(ctx, syncz.EntradaApagarMensagem{InstanciaID: "i", ChatJID: "c", MensagemID: "m"}); !errors.Is(err, syncz.ErrTransporteNaoSuporta) {
		t.Fatalf("gRPC apagar: quer ErrTransporteNaoSuporta, veio %v", err)
	}
	if _, err := grpc.EditarMensagem(ctx, syncz.EntradaEditarMensagem{InstanciaID: "i", ChatJID: "c", MensagemID: "m", Texto: "t"}); !errors.Is(err, syncz.ErrTransporteNaoSuporta) {
		t.Fatalf("gRPC editar: quer ErrTransporteNaoSuporta, veio %v", err)
	}
}

func TestApagarEEditarMensagem_Sandbox(t *testing.T) {
	ctx := context.Background()
	sbx := syncz.NovoSandbox()
	inst, err := sbx.CriarInstancia(ctx, syncz.EntradaCriarInstancia{Nome: "apagar"})
	if err != nil {
		t.Fatalf("CriarInstancia: %v", err)
	}
	r, err := sbx.ApagarMensagem(ctx, syncz.EntradaApagarMensagem{InstanciaID: inst.ID, ChatJID: "a@s.whatsapp.net", MensagemID: "m1"})
	if err != nil || r.Acao != "revoked" {
		t.Fatalf("apagar = %+v, %v", r, err)
	}
	r, err = sbx.EditarMensagem(ctx, syncz.EntradaEditarMensagem{InstanciaID: inst.ID, ChatJID: "a@s.whatsapp.net", MensagemID: "m1", Texto: "novo"})
	if err != nil || r.Acao != "edited" {
		t.Fatalf("editar = %+v, %v", r, err)
	}
	if _, err := sbx.EditarMensagem(ctx, syncz.EntradaEditarMensagem{InstanciaID: inst.ID, ChatJID: "a@s.whatsapp.net", MensagemID: "m1", Texto: strings.Repeat("a", 4097)}); !errors.Is(err, syncz.ErrInvalido) {
		t.Fatalf("texto longo: quer ErrInvalido, veio %v", err)
	}
	if _, err := sbx.ApagarMensagem(ctx, syncz.EntradaApagarMensagem{InstanciaID: "nao-existe", ChatJID: "a@s.whatsapp.net", MensagemID: "m1"}); !errors.Is(err, syncz.ErrNaoEncontrado) {
		t.Fatalf("instancia desconhecida: quer ErrNaoEncontrado, veio %v", err)
	}
}
