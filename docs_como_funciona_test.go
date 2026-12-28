package syncz_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Trava das notas de versão em docs/como-funciona.md (tarefa 1226, achado A-104).
// Cada versão citada tem de ter o seu parágrafo, e os símbolos que o texto
// nomeia têm de existir no código do SDK. A v0.7.0 não publicada em
// hub-now/syncz-go (A-107) também tem de estar dita no texto.
func TestComoFuncionaCitaV050V060V070(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("docs", "como-funciona.md"))
	if err != nil {
		t.Fatalf("falha ao ler docs/como-funciona.md: %v", err)
	}
	texto := string(doc)

	paragrafos := map[string]string{
		"v0.5.0": "A v0.5.0 (tag `sdk/v0.5.0`",
		"v0.6.0": "A v0.6.0 (tag `sdk/v0.6.0`",
		"v0.7.0": "A v0.7.0 (tag `sdk/v0.7.0`",
	}
	for versao, inicio := range paragrafos {
		if !strings.Contains(texto, inicio) {
			t.Errorf("como-funciona.md não tem o parágrafo da %s (esperado começar com %q)", versao, inicio)
		}
	}

	if !strings.Contains(texto, "a v0.7.0 **não foi publicada** em `hub-now/syncz-go`") {
		t.Error("como-funciona.md não registra que a v0.7.0 não foi publicada em hub-now/syncz-go")
	}

	// Símbolos nomeados nas notas de versão: se o código os renomear, o doc acusa.
	codigo := leiaCodigoDoSDK(t)
	simbolos := []string{
		"VotarEnquete", "EntradaVotarEnquete", "VotoEnquete",
		"ParearComTelefone", "HandlerReconectar", "AssinarReconexao", "ResolverAssinado",
		"PayloadRelinkRequired", "PayloadConnectionLost", "PayloadConnectionRestored", "PayloadConnectLinkOpened",
		"ListarContatos", "InjetarContatos", "ApagarMensagem", "EditarMensagem",
		"EntradaApagarMensagem", "EntradaEditarMensagem", "ResultadoAcaoMensagem",
	}
	for _, s := range simbolos {
		if !strings.Contains(codigo, s) {
			t.Errorf("símbolo %s citado em como-funciona.md não existe no código do SDK", s)
		}
	}
}

// leiaCodigoDoSDK junta o código Go de produção deste pacote (sem os testes).
func leiaCodigoDoSDK(t *testing.T) string {
	t.Helper()
	arquivos, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("falha ao listar o código do SDK: %v", err)
	}
	var b strings.Builder
	for _, a := range arquivos {
		if strings.HasSuffix(a, "_test.go") {
			continue
		}
		conteudo, err := os.ReadFile(a)
		if err != nil {
			t.Fatalf("falha ao ler %s: %v", a, err)
		}
		b.Write(conteudo)
	}
	return b.String()
}
