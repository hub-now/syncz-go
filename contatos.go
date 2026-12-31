package syncz

// contatos.go: ListarContatos, a agenda do WhatsApp da instância (spec contatos-da-instancia, R-23). Exige o escopo
// contacts:read no contrato aceito pelo titular: sem ele, ErrSemPermissao (403 escopo_negado). No REST vai por
// GET /api/v1/instances/{id}/contacts; no gRPC pela rpc ListContacts; no Dublê a agenda vem de InjetarContatos.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"

	synczv1 "github.com/hub-now/syncz-go/synczv1"
)

// EntradaListarContatos: Busca casa o nome (sem caixa e acento) ou os dígitos do número, até 100 caracteres (vazia =
// todos); Limite de 1 a 200 (0 = 50).
type EntradaListarContatos struct {
	InstanciaID string
	Busca       string
	Limite      int
}

// Contato é um contato da agenda do titular. Telefone só vem quando o JID é de número.
type Contato struct {
	JID           string
	Telefone      string
	Nome          string
	NomePerfil    string
	NomeComercial string
}

// ListarContatos (REST) busca na agenda da instância.
func (c *clienteREST) ListarContatos(ctx context.Context, e EntradaListarContatos) ([]Contato, error) {
	q := url.Values{}
	if e.Busca != "" {
		q.Set("q", e.Busca)
	}
	if e.Limite != 0 {
		q.Set("limit", strconv.Itoa(e.Limite))
	}
	path := fmt.Sprintf("/api/v1/instances/%s/contacts", url.PathEscape(e.InstanciaID))
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	_, corpo, err := c.requisicao(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	var res struct {
		Contacts []struct {
			JID          string `json:"jid"`
			Phone        string `json:"phone"`
			Name         string `json:"name"`
			PushName     string `json:"push_name"`
			BusinessName string `json:"business_name"`
		} `json:"contacts"`
	}
	if err := json.Unmarshal(corpo, &res); err != nil {
		return nil, fmt.Errorf("syncz: desserializar contatos: %w", err)
	}
	out := make([]Contato, len(res.Contacts))
	for i, r := range res.Contacts {
		out[i] = Contato{JID: r.JID, Telefone: r.Phone, Nome: r.Name, NomePerfil: r.PushName, NomeComercial: r.BusinessName}
	}
	return out, nil
}

// ListarContatos (gRPC) busca na agenda pela rpc ListContacts.
func (c *clienteGRPC) ListarContatos(ctx context.Context, e EntradaListarContatos) ([]Contato, error) {
	ctx, cancel := c.comPrazo(ctx)
	defer cancel()

	resp, err := c.cli.ListContacts(ctx, &synczv1.ListContactsRequest{InstanceId: e.InstanciaID, Q: e.Busca, Limit: int32(e.Limite)})
	if err != nil {
		return nil, mapearErroGRPC(err)
	}
	out := make([]Contato, len(resp.GetContacts()))
	for i, r := range resp.GetContacts() {
		out[i] = Contato{JID: r.GetJid(), Telefone: r.GetPhone(), Nome: r.GetName(), NomePerfil: r.GetPushName(), NomeComercial: r.GetBusinessName()}
	}
	return out, nil
}

// InjetarContatos (Dublê) troca a agenda da instância que ListarContatos lê.
func (s *sandboxCliente) InjetarContatos(instanciaID string, cs []Contato) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agendas == nil {
		s.agendas = make(map[string][]Contato)
	}
	s.agendas[instanciaID] = append([]Contato(nil), cs...)
}

// ListarContatos (Dublê) aplica as mesmas regras do servidor: validação de Busca e Limite, instância conhecida, busca
// por nome sem caixa e acento ou por dígitos, ordem por nome e corte no limite.
func (s *sandboxCliente) ListarContatos(_ context.Context, e EntradaListarContatos) ([]Contato, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checarErro(); err != nil {
		return nil, err
	}
	limite, err := validarBuscaContatos(e)
	if err != nil {
		return nil, err
	}
	if _, ok := s.instancias[e.InstanciaID]; !ok {
		return nil, novoErroAPI(ErrNaoEncontrado, "instancia nao encontrada")
	}
	busca, digitos := dobrarAcentos(e.Busca), soDigitosContato(e.Busca)
	out := []Contato{}
	for _, c := range s.agendas[e.InstanciaID] {
		if busca == "" || strings.Contains(dobrarAcentos(c.Nome+" "+c.NomePerfil+" "+c.NomeComercial), busca) ||
			(digitos != "" && strings.Contains(c.Telefone, digitos)) {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return dobrarAcentos(out[i].Nome) < dobrarAcentos(out[j].Nome) })
	if len(out) > limite {
		out = out[:limite]
	}
	return out, nil
}

// validarBuscaContatos espelha a validação do servidor e devolve o limite efetivo.
func validarBuscaContatos(e EntradaListarContatos) (int, error) {
	if len([]rune(e.Busca)) > 100 {
		return 0, novoErroAPI(ErrInvalido, "q: busca com mais de 100 caracteres")
	}
	if e.Limite == 0 {
		return 50, nil
	}
	if e.Limite < 1 || e.Limite > 200 {
		return 0, novoErroAPI(ErrInvalido, "limit: deve ser de 1 a 200")
	}
	return e.Limite, nil
}

var acentosContato = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ç", "c", "ñ", "n",
)

func dobrarAcentos(s string) string {
	return acentosContato.Replace(strings.ToLower(strings.TrimSpace(s)))
}

func soDigitosContato(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s)
}
