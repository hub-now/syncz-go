package syncz_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	syncz "github.com/hub-now/syncz-go"
)

// clienteFalso implementa só NovoLinkWizard (o handler não chama mais nada);
// os demais métodos vêm do Cliente embutido, que fica nil de propósito.
type clienteFalso struct {
	syncz.Cliente
	chamadas int
	erro     error
}

func (c *clienteFalso) NovoLinkWizard(_ context.Context, instanciaID string) (syncz.LinkWizard, error) {
	c.chamadas++
	if c.erro != nil {
		return syncz.LinkWizard{}, c.erro
	}
	return syncz.LinkWizard{
		InstanciaID: instanciaID,
		URL:         fmt.Sprintf("https://sync.exemplo/connect/link-%d", c.chamadas),
	}, nil
}

// pedir faz GET no handler e devolve a resposta gravada.
func pedir(h http.Handler, alvo string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, alvo, nil))
	return rec
}

// resolverFixo devolve sempre a mesma instância (o handler não se importa com a origem).
func resolverFixo(id string) func(*http.Request) (string, error) {
	return func(*http.Request) (string, error) { return id, nil }
}

// TestHandlerReconectar_302ComLinkNovoACadaClique (task 192, CA-12): cada clique
// gera um link novo na API (nada de cache) e responde 302 para ele.
func TestHandlerReconectar_302ComLinkNovoACadaClique(t *testing.T) {
	cli := &clienteFalso{}
	h := syncz.HandlerReconectar(cli, resolverFixo("inst-1"))

	primeiro := pedir(h, "/reconectar")
	segundo := pedir(h, "/reconectar")

	for i, rec := range []*httptest.ResponseRecorder{primeiro, segundo} {
		if rec.Code != http.StatusFound {
			t.Fatalf("clique %d: status %d, esperado 302", i+1, rec.Code)
		}
	}
	if cli.chamadas != 2 {
		t.Fatalf("NovoLinkWizard chamado %d vezes, esperado 2 (um por clique)", cli.chamadas)
	}
	if primeiro.Header().Get("Location") == segundo.Header().Get("Location") {
		t.Fatalf("dois cliques devolveram o mesmo link: %q", primeiro.Header().Get("Location"))
	}
	if loc := primeiro.Header().Get("Location"); loc != "https://sync.exemplo/connect/link-1" {
		t.Fatalf("Location = %q, esperado o link devolvido pela API", loc)
	}
}

// TestHandlerReconectar_404 (CA-12): resolver com erro, instância vazia e
// instância inexistente na API respondem 404 em texto simples.
func TestHandlerReconectar_404(t *testing.T) {
	t.Run("resolver falha", func(t *testing.T) {
		cli := &clienteFalso{}
		h := syncz.HandlerReconectar(cli, func(*http.Request) (string, error) {
			return "", errors.New("sem parametro")
		})
		if rec := pedir(h, "/x"); rec.Code != http.StatusNotFound {
			t.Fatalf("status %d, esperado 404", rec.Code)
		}
		if cli.chamadas != 0 {
			t.Fatalf("API chamada mesmo com resolver falho")
		}
	})

	t.Run("instancia vazia", func(t *testing.T) {
		cli := &clienteFalso{}
		h := syncz.HandlerReconectar(cli, resolverFixo(""))
		if rec := pedir(h, "/x"); rec.Code != http.StatusNotFound {
			t.Fatalf("status %d, esperado 404", rec.Code)
		}
		if cli.chamadas != 0 {
			t.Fatalf("API chamada com instância vazia")
		}
	})

	t.Run("API responde 404", func(t *testing.T) {
		cli := &clienteFalso{erro: syncz.ErrNaoEncontrado}
		h := syncz.HandlerReconectar(cli, resolverFixo("inst-sumiu"))
		rec := pedir(h, "/x")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status %d, esperado 404", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "" {
			t.Fatalf("404 não pode redirecionar, Location = %q", loc)
		}
	})
}

// TestHandlerReconectar_500 (CA-12): erro da API que não é 404 (ex.: 500 ou
// falha de rede) vira 500 com texto curto, sem vazar o detalhe interno.
func TestHandlerReconectar_500(t *testing.T) {
	detalhe := "dial tcp 10.0.0.5:8443: connection refused"
	cli := &clienteFalso{erro: errors.New(detalhe)}
	h := syncz.HandlerReconectar(cli, resolverFixo("inst-1"))

	rec := pedir(h, "/x")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, esperado 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "10.0.0.5") || strings.Contains(rec.Body.String(), "connection refused") {
		t.Fatalf("500 vazou detalhe interno: %q", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q, esperado texto simples", ct)
	}
}

// TestHandlerReconectar_500LogaCausaSemSegredo: o 500 grava UMA linha de erro
// com método, caminho sem query, instância e causa; token, Bearer, senha e
// userinfo de URL que vierem na causa saem mascarados do log.
func TestHandlerReconectar_500LogaCausaSemSegredo(t *testing.T) {
	var buf bytes.Buffer
	antigo := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(antigo)

	causa := `gateway 500: POST https://usr:senhaurl@api.exemplo/v1/wizard?t=inst-1.SIGSEGREDO ` +
		`Authorization: Bearer chave-supersecreta token=tok-123 {"senha":"s3nha-json"} ` +
		`dial tcp 10.0.0.5:8443: connection refused`
	cli := &clienteFalso{erro: errors.New(causa)}
	h := syncz.HandlerReconectar(cli, resolverFixo("inst-1"))

	rec := pedir(h, "/reconectar?t=inst-1.SIGSEGREDO")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, esperado 500", rec.Code)
	}

	log := buf.String()
	if n := strings.Count(strings.TrimRight(log, "\n"), "\n") + 1; n != 1 {
		t.Fatalf("log com %d linhas, esperado 1: %q", n, log)
	}
	for _, esperado := range []string{
		"reconexao.erro_interno", "metodo=GET", "caminho=/reconectar",
		"instancia=inst-1", "connection refused", "10.0.0.5",
	} {
		if !strings.Contains(log, esperado) {
			t.Fatalf("log sem %q: %q", esperado, log)
		}
	}
	for _, segredo := range []string{
		"SIGSEGREDO", "chave-supersecreta", "tok-123", "s3nha-json", "senhaurl",
	} {
		if strings.Contains(log, segredo) {
			t.Fatalf("log vazou %q: %q", segredo, log)
		}
	}
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("resposta 500 vazou causa: %q", rec.Body.String())
	}
}

// TestAssinarReconexao_ResolverAssinado (task 192, CA-12): o link longo do
// tenant leva o token assinado; o token íntegro resolve a instância, e
// token adulterado ou com outro segredo não resolve.
func TestAssinarReconexao_ResolverAssinado(t *testing.T) {
	segredo := []byte("segredo-do-tenant")
	token := syncz.AssinarReconexao(segredo, "inst-1")
	resolver := syncz.ResolverAssinado(segredo, "t")

	id, err := resolver(httptest.NewRequest(http.MethodGet, "/reconectar?t="+token, nil))
	if err != nil || id != "inst-1" {
		t.Fatalf("token íntegro: id=%q err=%v, esperado inst-1", id, err)
	}

	adulterado := strings.Replace(token, "inst-1.", "inst-2.", 1)
	if _, err := resolver(httptest.NewRequest(http.MethodGet, "/reconectar?t="+adulterado, nil)); err == nil {
		t.Fatal("token com instância trocada foi aceito")
	}

	outroSegredo := syncz.ResolverAssinado([]byte("outro"), "t")
	if _, err := outroSegredo(httptest.NewRequest(http.MethodGet, "/reconectar?t="+token, nil)); err == nil {
		t.Fatal("token assinado com outro segredo foi aceito")
	}

	if _, err := resolver(httptest.NewRequest(http.MethodGet, "/reconectar", nil)); err == nil {
		t.Fatal("requisição sem o parâmetro foi aceita")
	}
}

// TestHandlerReconectar_ComResolverAssinado: a ponta a ponta do link longo do
// tenant: token íntegro → 302; token adulterado → 404 (sem chamar a API).
func TestHandlerReconectar_ComResolverAssinado(t *testing.T) {
	segredo := []byte("segredo-do-tenant")
	cli := &clienteFalso{}
	h := syncz.HandlerReconectar(cli, syncz.ResolverAssinado(segredo, "t"))

	token := syncz.AssinarReconexao(segredo, "inst-1")
	if rec := pedir(h, "/reconectar?t="+token); rec.Code != http.StatusFound {
		t.Fatalf("token íntegro: status %d, esperado 302", rec.Code)
	}

	adulterado := strings.Replace(token, "inst-1.", "inst-2.", 1)
	if rec := pedir(h, "/reconectar?t="+adulterado); rec.Code != http.StatusNotFound {
		t.Fatalf("token adulterado: status %d, esperado 404", rec.Code)
	}
	if cli.chamadas != 1 {
		t.Fatalf("API chamada %d vezes, esperado 1 (só o token íntegro)", cli.chamadas)
	}
}

// O 500 do SDK usa a mesma máscara do servidor: client_secret, token de query,
// JSON de segredo e senha de URL não podem sair no log; o resto fica legível.
func TestHandlerReconectar_500MascaraSegredosDaCausa(t *testing.T) {
	var buf bytes.Buffer
	antigo := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(antigo)

	causa := `GET https://x/y?access_token=abc123&ok=1 client_secret=qqq777 ` +
		`postgresql://app:hunter2@db/x {"token":"zzz999"} token=base777`
	cli := &clienteFalso{erro: errors.New(causa)}
	h := syncz.HandlerReconectar(cli, resolverFixo("inst-1"))

	pedir(h, "/reconectar?t=inst-1.ASSINATURA")

	log := buf.String()
	for _, segredo := range []string{"abc123", "qqq777", "hunter2", "zzz999", "base777"} {
		if strings.Contains(log, segredo) {
			t.Fatalf("log do SDK vazou %q: %q", segredo, log)
		}
	}
	if !strings.Contains(log, "ok=1") {
		t.Fatalf("o resto da causa deveria continuar legível: %q", log)
	}
}

// A URL de upload de mídia do whatsmeow leva auth=; a máscara do SDK tem que tirar o valor e deixar author= intacto.
func TestHandlerReconectar_500MascaraAuthDeMidia(t *testing.T) {
	var buf bytes.Buffer
	antigo := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(antigo)

	causa := `Put "https://mmg.example/up?auth=cred777&x=1" author=Diego`
	cli := &clienteFalso{erro: errors.New(causa)}
	h := syncz.HandlerReconectar(cli, resolverFixo("inst-1"))

	pedir(h, "/reconectar?t=inst-1.ASSINATURA")

	log := buf.String()
	if strings.Contains(log, "cred777") {
		t.Fatalf("log do SDK vazou o auth= da mídia: %q", log)
	}
	if !strings.Contains(log, "author=Diego") {
		t.Fatalf("author= deveria continuar legível: %q", log)
	}
}

// Segredo com sufixo no nome (secret_key, api_key_prod, token_acesso) tem que sair
// mascarado, como já acontece em internal/nucleo/obs. Valores falsos.
func TestHandlerReconectar_500MascaraSegredoComSufixo(t *testing.T) {
	var buf bytes.Buffer
	antigo := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(antigo)

	causa := `falha secret_key=fake-sk-111 api_key_prod=fake-ak-222 token_acesso=fake-ta-333 ` +
		`api_key_v2=fake-av2-777 {"secret_key":"fake-js-444"} chave: fake-ch-555 pass=fake-pw-666 ok=1`
	cli := &clienteFalso{erro: errors.New(causa)}
	h := syncz.HandlerReconectar(cli, resolverFixo("inst-1"))

	pedir(h, "/reconectar?t=inst-1.ASSINATURA")

	log := buf.String()
	for _, segredo := range []string{"fake-sk-111", "fake-ak-222", "fake-av2-777", "fake-ta-333", "fake-js-444", "fake-ch-555", "fake-pw-666"} {
		if strings.Contains(log, segredo) {
			t.Fatalf("log do SDK vazou %q: %q", segredo, log)
		}
	}
	if !strings.Contains(log, "ok=1") {
		t.Fatalf("o resto da causa deveria continuar legível: %q", log)
	}
}
