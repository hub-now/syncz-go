package syncz_test

// CA-07 (contatos-da-instancia): ListarContatos no REST, no gRPC (ainda sem rpc) e no Dublê, com erros tipados.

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

func TestListarContatos_REST(t *testing.T) {
	var query string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/instances/inst-1/contacts", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		_ = json.NewEncoder(w).Encode(map[string]any{"contacts": []map[string]any{
			{"jid": "5511987654321@s.whatsapp.net", "phone": "5511987654321", "name": "Ana Dentista", "push_name": "Ana"},
		}})
	})
	mux.HandleFunc("GET /api/v1/instances/inst-sem-escopo/contacts", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"type":"escopo_negado","title":"Forbidden","status":403}`))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	cli, err := syncz.Novo(syncz.Opcoes{BaseURL: ts.URL, ChaveAPI: "secret-token", HTTPClient: ts.Client()})
	if err != nil {
		t.Fatalf("Novo: %v", err)
	}
	defer func() { _ = cli.Fechar() }()

	cs, err := cli.ListarContatos(context.Background(), syncz.EntradaListarContatos{InstanciaID: "inst-1", Busca: "ana", Limite: 20})
	if err != nil {
		t.Fatalf("ListarContatos: %v", err)
	}
	if len(cs) != 1 || cs[0].Nome != "Ana Dentista" || cs[0].Telefone != "5511987654321" || cs[0].NomePerfil != "Ana" {
		t.Fatalf("contatos = %+v", cs)
	}
	if !strings.Contains(query, "q=ana") || !strings.Contains(query, "limit=20") {
		t.Fatalf("query = %q, quer q=ana e limit=20", query)
	}
	if _, err := cli.ListarContatos(context.Background(), syncz.EntradaListarContatos{InstanciaID: "inst-sem-escopo"}); !errors.Is(err, syncz.ErrSemPermissao) {
		t.Fatalf("sem escopo: quer ErrSemPermissao, veio %v", err)
	}
}

func TestListarContatos_GRPCAindaSemRPC(t *testing.T) {
	grpc := syncz.NovoClienteGRPCComConn(nil, func() error { return nil })
	if _, err := grpc.ListarContatos(context.Background(), syncz.EntradaListarContatos{InstanciaID: "i"}); !errors.Is(err, syncz.ErrTransporteNaoSuporta) {
		t.Fatalf("gRPC: quer ErrTransporteNaoSuporta, veio %v", err)
	}
}

func TestListarContatos_Sandbox(t *testing.T) {
	ctx := context.Background()
	sbx := syncz.NovoSandbox()
	inst, err := sbx.CriarInstancia(ctx, syncz.EntradaCriarInstancia{Nome: "agenda"})
	if err != nil {
		t.Fatalf("CriarInstancia: %v", err)
	}
	sbx.InjetarContatos(inst.ID, []syncz.Contato{
		{JID: "5521933334444@s.whatsapp.net", Telefone: "5521933334444", Nome: "João Silva"},
		{JID: "5511987654321@s.whatsapp.net", Telefone: "5511987654321", Nome: "Ana Dentista"},
	})

	casos := []struct {
		busca string
		quer  []string
	}{
		{"", []string{"Ana Dentista", "João Silva"}},
		{"JOAO", []string{"João Silva"}},
		{"98765", []string{"Ana Dentista"}},
	}
	for _, c := range casos {
		cs, err := sbx.ListarContatos(ctx, syncz.EntradaListarContatos{InstanciaID: inst.ID, Busca: c.busca})
		if err != nil || len(cs) != len(c.quer) {
			t.Fatalf("busca %q = %+v (%v), quer %v", c.busca, cs, err, c.quer)
		}
		for i := range cs {
			if cs[i].Nome != c.quer[i] {
				t.Fatalf("busca %q = %+v, quer %v", c.busca, cs, c.quer)
			}
		}
	}
	if _, err := sbx.ListarContatos(ctx, syncz.EntradaListarContatos{InstanciaID: inst.ID, Limite: 201}); !errors.Is(err, syncz.ErrInvalido) {
		t.Fatalf("limit 201: quer ErrInvalido, veio %v", err)
	}
	if _, err := sbx.ListarContatos(ctx, syncz.EntradaListarContatos{InstanciaID: "outra"}); !errors.Is(err, syncz.ErrNaoEncontrado) {
		t.Fatalf("instância desconhecida: quer ErrNaoEncontrado, veio %v", err)
	}
}
