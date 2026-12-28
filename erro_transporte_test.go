package syncz_test

// Erro de rede do SDK não pode levar a URL (a URL de capacidade de mídia é a própria credencial). O *url.Error do
// http.Client repete a URL inteira; o SDK tira o caminho e a query e mantém a causa para errors.Is/As.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	syncz "github.com/hub-now/syncz-go"
)

const tokenSecreto = "TOKEN-SECRETO-123"

var errConexaoRecusada = errors.New("connection refused")

// transporteRecusado simula a falha de rede: nenhuma conexão sai, o erro volta como o http.Client o devolve.
type transporteRecusado struct{}

func (transporteRecusado) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errConexaoRecusada
}

func clienteRecusado(t *testing.T) syncz.Cliente {
	t.Helper()
	cli, err := syncz.Novo(syncz.Opcoes{
		BaseURL:    "http://gateway.exemplo",
		ChaveAPI:   "chave-de-api",
		HTTPClient: &http.Client{Transport: transporteRecusado{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return cli
}

func verificaSemTokenMasComCausa(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("esperava erro de rede")
	}
	if strings.Contains(err.Error(), tokenSecreto) {
		t.Fatalf("erro vazou o token da URL: %v", err)
	}
	if !errors.Is(err, errConexaoRecusada) {
		t.Errorf("a causa real precisa continuar acessível por errors.Is: %v", err)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("a causa real precisa continuar na mensagem: %v", err)
	}
	var ue *url.Error
	if !errors.As(err, &ue) {
		t.Errorf("errors.As(*url.Error) deixou de funcionar: %v", err)
	}
}

func TestErroDeRede_BaixarMidiaNaoVazaURL(t *testing.T) {
	cli := clienteRecusado(t)
	_, err := cli.BaixarMidia(context.Background(), "/media/d/"+tokenSecreto)
	verificaSemTokenMasComCausa(t, err)
}

func TestErroDeRede_CriarRequisicaoNaoVazaURL(t *testing.T) {
	cli := clienteRecusado(t)
	// "%zz" é escape inválido: o url.Parse de NewRequest falha e o erro ecoa a URL com o token.
	_, err := cli.BaixarMidia(context.Background(), "/media/d/%zz"+tokenSecreto)
	if err == nil {
		t.Fatal("esperava erro ao criar a requisição")
	}
	if strings.Contains(err.Error(), tokenSecreto) {
		t.Fatalf("erro de criar requisição vazou o token: %v", err)
	}
}

func TestErroDeRede_StreamEventosNaoVazaQuery(t *testing.T) {
	cli := clienteRecusado(t)
	streamer, ok := cli.(syncz.ClienteEventosStream)
	if !ok {
		t.Fatal("cliente REST sem ClienteEventosStream")
	}
	_, err := streamer.AcompanharEventos(context.Background(), tokenSecreto, 0)
	verificaSemTokenMasComCausa(t, err)
}

func TestErroDeRede_StreamPareamentoNaoVazaCaminho(t *testing.T) {
	cli := clienteRecusado(t)
	streamer, ok := cli.(syncz.ClientePareamentoStream)
	if !ok {
		t.Fatal("cliente REST sem ClientePareamentoStream")
	}
	_, err := streamer.AcompanharPareamento(context.Background(), tokenSecreto)
	verificaSemTokenMasComCausa(t, err)
}
