package syncz_test

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	syncz "github.com/hub-now/syncz-go"
)

// Trava OpenAPI ↔ SDK (P-1): toda rota /api/v1 do contrato REST tem de ter um método do SDK que a chama, provado por
// chamada de verdade contra um servidor de teste, ou um motivo escrito em rotasSemMetodo. Rota nova sem uma das duas
// coisas reprova. Fora de /api/v1 (/admin, /api/sessao) é do operador e do painel, não da empresa que usa o SDK.

const (
	motivoTitular = "usa o token do titular dos dados, não a chave de API da empresa que o SDK carrega"
)

var rotasSemMetodo = map[string]string{
	"POST /api/v1/instances/{id}/mcp":                         "é o servidor MCP: quem fala com ele é o cliente MCP do agente de IA",
	"GET /api/v1/instances/{id}/subject/summary":              motivoTitular,
	"GET /api/v1/instances/{id}/subject/access-log":           motivoTitular,
	"GET /api/v1/instances/{id}/subject/export":               motivoTitular,
	"DELETE /api/v1/instances/{id}/subject/data":              motivoTitular,
	"DELETE /api/v1/instances/{id}/subject/data/{contact_id}": motivoTitular,
	"POST /api/v1/instances/{id}/subject/revoke":              motivoTitular,
}

// chamadasDoSDK: para cada rota, a chamada do SDK que tem de bater nela. O erro de retorno não importa (o servidor de
// teste responde 404 a tudo); o que se confere é o método e o caminho que chegaram.
var chamadasDoSDK = map[string]func(context.Context, syncz.Cliente){
	"POST /api/v1/instances": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.CriarInstancia(ctx, syncz.EntradaCriarInstancia{Nome: "n", Telefone: "5511999999999"})
	},
	"GET /api/v1/instances": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.ListarInstancias(ctx, syncz.EntradaListarInstancias{})
	},
	"GET /api/v1/instances/{id}": func(ctx context.Context, c syncz.Cliente) { _, _ = c.ObterInstancia(ctx, "i") },
	"PATCH /api/v1/instances/{id}": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.AtualizarEstadoDesejado(ctx, "i", "connected")
	},
	"POST /api/v1/instances/{id}/wizard-link":    func(ctx context.Context, c syncz.Cliente) { _, _ = c.NovoLinkWizard(ctx, "i") },
	"POST /api/v1/instances/{id}/subject-access": func(ctx context.Context, c syncz.Cliente) { _, _ = c.EmitirAcessoTitular(ctx, "i") },
	"GET /api/v1/instances/{id}/pairing":         func(ctx context.Context, c syncz.Cliente) { _, _ = c.EstadoPareamento(ctx, "i") },
	"GET /api/v1/instances/{id}/pairing/stream": func(ctx context.Context, c syncz.Cliente) {
		if s, ok := c.(syncz.ClientePareamentoStream); ok {
			_, _ = s.AcompanharPareamento(ctx, "i")
		}
	},
	"GET /api/v1/instances/{id}/contract": func(ctx context.Context, c syncz.Cliente) { _, _ = c.Contrato(ctx, "i") },
	"POST /api/v1/instances/{id}/consent": func(ctx context.Context, c syncz.Cliente) {
		_ = c.RegistrarAceite(ctx, syncz.EntradaAceite{InstanciaID: "i", IPTitular: "203.0.113.9"})
	},
	"POST /api/v1/instances/{id}/consent/request": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.SolicitarConsentimento(ctx, syncz.EntradaSolicitarConsentimento{InstanciaID: "i", Via: "whatsapp"})
	},
	"POST /api/v1/instances/{id}/revoke": func(ctx context.Context, c syncz.Cliente) { _, _ = c.RevogarInstancia(ctx, "i") },
	"POST /api/v1/instances/{id}/unpair": func(ctx context.Context, c syncz.Cliente) { _, _ = c.Desparear(ctx, "i") },
	"POST /api/v1/instances/{id}/messages": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.Enviar(ctx, syncz.EntradaEnvio{InstanciaID: "i", Para: "5511999999999", Texto: "t"})
	},
	"GET /api/v1/instances/{id}/messages/{message_id}": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.StatusMensagem(ctx, "i", "m")
	},
	"GET /api/v1/instances/{id}/policy": func(ctx context.Context, c syncz.Cliente) { _, _ = c.ObterPolitica(ctx, "i") },
	"PUT /api/v1/instances/{id}/policy": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.AtualizarPolitica(ctx, "i", []byte(`{}`))
	},
	"POST /api/v1/instances/{id}/groups": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.CriarGrupo(ctx, syncz.EntradaGrupo{InstanciaID: "i", Assunto: "a", Participantes: []string{"p"}})
	},
	"PATCH /api/v1/instances/{id}/groups/{gid}": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.AtualizarNomeGrupo(ctx, syncz.EntradaAtualizarNomeGrupo{InstanciaID: "i", GrupoJID: "g"})
	},
	"PUT /api/v1/instances/{id}/groups/{gid}/photo": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.AtualizarFotoGrupo(ctx, syncz.EntradaAtualizarFotoGrupo{InstanciaID: "i", GrupoJID: "g", Foto: []byte("f")})
	},
	"POST /api/v1/instances/{id}/groups/{gid}/leave": func(ctx context.Context, c syncz.Cliente) {
		_ = c.SairGrupo(ctx, syncz.EntradaSairGrupo{InstanciaID: "i", GrupoJID: "g"})
	},
	"POST /api/v1/instances/{id}/groups/{gid}/participants": func(ctx context.Context, c syncz.Cliente) {
		_ = c.AdicionarParticipantes(ctx, syncz.EntradaParticipantes{InstanciaID: "i", GrupoJID: "g", Participantes: []string{"p"}})
	},
	"DELETE /api/v1/instances/{id}/groups/{gid}/participants": func(ctx context.Context, c syncz.Cliente) {
		_ = c.RemoverParticipantes(ctx, syncz.EntradaParticipantes{InstanciaID: "i", GrupoJID: "g", Participantes: []string{"p"}})
	},
	"GET /api/v1/instances/{id}/groups/{gid}/invite-link": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.LinkConviteGrupo(ctx, syncz.EntradaLinkConvite{InstanciaID: "i", GrupoJID: "g"})
	},
	"POST /api/v1/instances/{id}/chats/{jid}/pin": func(ctx context.Context, c syncz.Cliente) {
		_ = c.FixarChat(ctx, syncz.EntradaFixarChat{InstanciaID: "i", ChatJID: "c"})
	},
	"POST /api/v1/instances/{id}/chats/{jid}/read": func(ctx context.Context, c syncz.Cliente) {
		_ = c.MarcarLido(ctx, syncz.EntradaMarcarLido{InstanciaID: "i", ChatJID: "c"})
	},
	"POST /api/v1/instances/{id}/chats/{jid}/read-state": func(ctx context.Context, c syncz.Cliente) {
		_ = c.DefinirLeituraChat(ctx, syncz.EntradaDefinirLeituraChat{InstanciaID: "i", ChatJID: "c"})
	},
	"POST /api/v1/instances/{id}/chats/{jid}/messages/{message_id}/revoke": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.ApagarMensagem(ctx, syncz.EntradaApagarMensagem{InstanciaID: "i", ChatJID: "c", MensagemID: "m"})
	},
	"POST /api/v1/instances/{id}/chats/{jid}/messages/{message_id}/edit": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.EditarMensagem(ctx, syncz.EntradaEditarMensagem{InstanciaID: "i", ChatJID: "c", MensagemID: "m", Texto: "t"})
	},
	"POST /api/v1/instances/{id}/check-numbers": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.VerificarNumeros(ctx, syncz.EntradaVerificarNumeros{InstanciaID: "i"})
	},
	"GET /api/v1/instances/{id}/contacts": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.ListarContatos(ctx, syncz.EntradaListarContatos{InstanciaID: "i"})
	},
	"GET /api/v1/instances/{id}/operations/{op_id}": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.StatusOperacao(ctx, "i", "o")
	},
	"GET /api/v1/instances/{id}/group-events": func(ctx context.Context, c syncz.Cliente) {
		if l, ok := c.(syncz.ClienteListagensGrupo); ok {
			_, _ = l.ListarEventosGrupo(ctx, syncz.EntradaListarEventosGrupo{InstanciaID: "i"})
		}
	},
	"POST /api/v1/instances/{id}/group-events": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.CriarEventoGrupo(ctx, syncz.EntradaCriarEventoGrupo{InstanciaID: "i", GrupoJID: "g", Titulo: "t"})
	},
	"PATCH /api/v1/instances/{id}/group-events/{event_id}": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.AtualizarEventoGrupo(ctx, syncz.EntradaAtualizarEventoGrupo{InstanciaID: "i", EventoID: "e"})
	},
	"POST /api/v1/instances/{id}/group-events/{event_id}/cancel": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.CancelarEventoGrupo(ctx, syncz.EntradaCancelarEventoGrupo{InstanciaID: "i", EventoID: "e"})
	},
	"POST /api/v1/instances/{id}/group-events/{event_id}/response": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.ResponderEventoGrupo(ctx, syncz.EntradaResponderEventoGrupo{InstanciaID: "i", EventoID: "e", Resposta: "going"})
	},
	"GET /api/v1/instances/{id}/polls": func(ctx context.Context, c syncz.Cliente) {
		if l, ok := c.(syncz.ClienteListagensGrupo); ok {
			_, _ = l.ListarEnquetes(ctx, syncz.EntradaListarEnquetes{InstanciaID: "i"})
		}
	},
	"POST /api/v1/instances/{id}/polls": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.CriarEnquete(ctx, syncz.EntradaCriarEnquete{InstanciaID: "i", GrupoJID: "g", Pergunta: "p", Opcoes: []string{"a", "b"}})
	},
	"GET /api/v1/instances/{id}/polls/{poll_id}/results": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.ResultadoEnquete(ctx, "i", "p")
	},
	"POST /api/v1/instances/{id}/polls/{poll_id}/close": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.EncerrarEnquete(ctx, "i", "p")
	},
	"POST /api/v1/instances/{id}/polls/{poll_id}/vote": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.VotarEnquete(ctx, syncz.EntradaVotarEnquete{InstanciaID: "i", PollID: "p", Opcoes: []string{"a"}})
	},
	"GET /api/v1/events/stream": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.ConsultarEventos(ctx, syncz.OpcoesConsultaEventos{})
	},
	"GET /api/v1/contract": func(ctx context.Context, c syncz.Cliente) {
		if s, ok := c.(syncz.ClienteContratoTenant); ok {
			_, _ = s.ObterContratoTenant(ctx)
		}
	},
	"GET /api/v1/usage": func(ctx context.Context, c syncz.Cliente) { _, _ = c.ObterUso(ctx, "t") },
	"PUT /api/v1/webhook": func(ctx context.Context, c syncz.Cliente) {
		_, _ = c.DefinirWebhook(ctx, "https://exemplo.invalid/w", nil)
	},
	"GET /api/v1/webhook":                func(ctx context.Context, c syncz.Cliente) { _, _ = c.ConsultarWebhook(ctx) },
	"DELETE /api/v1/webhook":             func(ctx context.Context, c syncz.Cliente) { _ = c.ApagarWebhook(ctx) },
	"POST /api/v1/webhook/test":          func(ctx context.Context, c syncz.Cliente) { _, _ = c.TestarWebhook(ctx) },
	"POST /api/v1/webhook/rotate-secret": func(ctx context.Context, c syncz.Cliente) { _, _ = c.RotacionarSegredoWebhook(ctx) },
}

var (
	linhaDeCaminho = regexp.MustCompile(`^  (/[^:]*):\s*$`)
	linhaDeMetodo  = regexp.MustCompile(`^    (get|post|put|patch|delete):\s*$`)
	parametro      = regexp.MustCompile(`\\\{[^/]+?\\\}`)
)

// rotasDoContrato lê "MÉTODO /caminho" da seção paths, sem dependência de YAML (o SDK só depende do que publica).
func rotasDoContrato(yaml string) []string {
	var rotas []string
	caminho, emPaths := "", false
	for _, l := range strings.Split(strings.ReplaceAll(yaml, "\r\n", "\n"), "\n") {
		if l != "" && l[0] != ' ' && l[0] != '#' {
			emPaths = strings.TrimSpace(l) == "paths:"
			continue
		}
		if !emPaths {
			continue
		}
		if m := linhaDeCaminho.FindStringSubmatch(l); m != nil {
			caminho = m[1]
		} else if m := linhaDeMetodo.FindStringSubmatch(l); m != nil && strings.HasPrefix(caminho, "/api/v1/") {
			rotas = append(rotas, strings.ToUpper(m[1])+" "+caminho)
		}
	}
	return rotas
}

func TestTodaRotaDoOpenAPITemMetodoNoSDK(t *testing.T) {
	raiz := filepath.Join("..", "..")
	// No repositório publicado (hub-now/syncz-go) não existe o gateway: nada a comparar. A marca é o .proto, e não o
	// próprio OpenAPI, para que mover o contrato dentro do gateway reprove em vez de pular.
	if _, err := os.Stat(filepath.Join(raiz, "proto", "syncz", "v1", "syncz.proto")); errors.Is(err, fs.ErrNotExist) {
		t.Skip("fora do repositório do gateway: sem contrato OpenAPI para comparar")
	}
	yaml, err := os.ReadFile(filepath.Join(raiz, "docs", "current", "api-contract.openapi.yaml"))
	if err != nil {
		t.Fatalf("ler o contrato OpenAPI: %v", err)
	}

	var mu sync.Mutex
	var recebidas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		recebidas = append(recebidas, r.Method+" "+r.URL.EscapedPath())
		mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	cli, err := syncz.Novo(syncz.Opcoes{BaseURL: srv.URL, ChaveAPI: "k", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatalf("criar cliente rest: %v", err)
	}
	defer cli.Fechar()

	doContrato := map[string]bool{}
	for _, rota := range rotasDoContrato(string(yaml)) {
		doContrato[rota] = true
		chamar, temMetodo := chamadasDoSDK[rota]
		_, dispensada := rotasSemMetodo[rota]
		switch {
		case temMetodo && dispensada:
			t.Errorf("%s está em chamadasDoSDK e em rotasSemMetodo: deixe só em um", rota)
		case dispensada:
		case !temMetodo:
			t.Errorf("rota sem método no SDK: %s (crie o método e ponha em chamadasDoSDK, ou justifique em rotasSemMetodo)", rota)
		default:
			mu.Lock()
			recebidas = nil
			mu.Unlock()
			chamar(context.Background(), cli)
			padrao := regexp.MustCompile("^" + parametro.ReplaceAllString(regexp.QuoteMeta(rota), `[^/]+`) + "$")
			mu.Lock()
			if len(recebidas) != 1 || !padrao.MatchString(recebidas[0]) {
				t.Errorf("%s: a chamada do SDK fez %q", rota, recebidas)
			}
			mu.Unlock()
		}
	}
	if len(doContrato) == 0 {
		t.Fatal("nenhuma rota /api/v1 lida do contrato: o formato do arquivo mudou")
	}
	for rota := range chamadasDoSDK {
		if !doContrato[rota] {
			t.Errorf("chamadasDoSDK cita rota que não está no contrato: %s", rota)
		}
	}
	for rota := range rotasSemMetodo {
		if !doContrato[rota] {
			t.Errorf("rotasSemMetodo cita rota que não está no contrato: %s", rota)
		}
	}
}
