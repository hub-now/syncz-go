package syncz_test

// URL base que não parseia: o erro de url.Parse repete trechos da URL (inclusive a senha do userinfo). A mensagem
// não pode levar essa causa; vira texto fixo que manda conferir a URL base.

import (
	"context"
	"net/http"
	"strings"
	"testing"

	syncz "github.com/hub-now/syncz-go"
)

func TestErroDeURLBaseInvalida_NaoVazaSenha(t *testing.T) {
	const senha = "SENHA-FICTICIA-987"
	bases := map[string]string{
		"barra":  "http://u:" + senha + "/ficticia@127.0.0.1:1",
		"jogo":   "http://u:" + senha + "#ficticia@127.0.0.1:1",
		"escape": "http://u:" + senha + "%zzficticia@127.0.0.1:1",
	}
	for nome, base := range bases {
		t.Run(nome, func(t *testing.T) {
			cli, err := syncz.Novo(syncz.Opcoes{
				BaseURL:    base,
				ChaveAPI:   "chave-de-api",
				HTTPClient: &http.Client{Transport: transporteRecusado{}},
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = cli.ObterInstancia(context.Background(), "inst-1")
			if err == nil {
				t.Fatal("esperava erro com URL base inválida")
			}
			if strings.Contains(err.Error(), senha) || strings.Contains(err.Error(), "ficticia") {
				t.Fatalf("erro vazou pedaço da URL base: %v", err)
			}
			if !strings.Contains(err.Error(), "URL base") {
				t.Errorf("mensagem deveria mandar conferir a URL base: %v", err)
			}
		})
	}
}
