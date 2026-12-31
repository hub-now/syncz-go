package syncz

// listagens_grupo.go: ListarEventosGrupo e ListarEnquetes, as listagens paginadas de eventos de grupo (GET
// /api/v1/instances/{id}/group-events) e de enquetes (GET /api/v1/instances/{id}/polls). No gRPC usam as rpcs
// ListGroupEvents e ListPolls. Ordem e corte seguem o servidor: mais recente primeiro (início do evento, ou criação
// da enquete), limite 0 = 50 e acima de 200 vale 200. Cursor inválido vira a primeira página, como no servidor.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	synczv1 "github.com/hub-now/syncz-go/synczv1"
)

// EntradaListarEventosGrupo parâmetros de GET .../group-events. Zero em InicioApos/InicioAntes = sem filtro (o
// intervalo é fechado: inclui os instantes iguais). Cursor vem de ListaEventosGrupo.ProximoCursor ("" = primeira página).
type EntradaListarEventosGrupo struct {
	InstanciaID       string
	GrupoJID          string
	IncluirCancelados bool
	InicioApos        time.Time
	InicioAntes       time.Time
	Limite            int
	Cursor            string
}

// ListaEventosGrupo é uma página de eventos. ProximoCursor vazio = última página.
type ListaEventosGrupo struct {
	Eventos       []EventoGrupo
	ProximoCursor string
}

// EntradaListarEnquetes parâmetros de GET .../polls. Mesmas regras de Limite e Cursor de EntradaListarEventosGrupo.
type EntradaListarEnquetes struct {
	InstanciaID       string
	GrupoJID          string
	IncluirEncerradas bool
	Limite            int
	Cursor            string
}

// ListaEnquetes é uma página de enquetes. ProximoCursor vazio = última página.
type ListaEnquetes struct {
	Enquetes      []Enquete
	ProximoCursor string
}

// ClienteListagensGrupo é implementado pelos transportes de Cliente que servem as listagens de eventos de grupo e de
// enquetes. Fica fora da interface Cliente de propósito: ela tem de ficar com 50 métodos (CA-12, o SDK não ganha método
// na interface pública), então a capacidade nova entra como interface opcional, mesmo critério de
// ClienteContratoTenant. Descubra o suporte por asserção de tipo:
//
//	if l, ok := cli.(syncz.ClienteListagensGrupo); ok {
//	    res, err := l.ListarEventosGrupo(ctx, syncz.EntradaListarEventosGrupo{InstanciaID: "..."})
//	    ...
//	}
type ClienteListagensGrupo interface {
	ListarEventosGrupo(ctx context.Context, e EntradaListarEventosGrupo) (ListaEventosGrupo, error)
	ListarEnquetes(ctx context.Context, e EntradaListarEnquetes) (ListaEnquetes, error)
}

// Os três transportes e o Dublê implementam a interface opcional.
var (
	_ ClienteListagensGrupo = (*clienteREST)(nil)
	_ ClienteListagensGrupo = (*clienteGRPC)(nil)
	_ ClienteListagensGrupo = (*sandboxCliente)(nil)
)

// limiteListagem aplica o padrão do servidor: 0 (ou menos) vira 50 e acima de 200 vira 200.
func limiteListagem(l int) int {
	switch {
	case l <= 0:
		return 50
	case l > 200:
		return 200
	}
	return l
}

// unixOpcional devolve os segundos Unix do instante, ou 0 (sem filtro) quando o instante é zero.
func unixOpcional(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// ListarEventosGrupo (REST) consulta GET .../group-events.
func (c *clienteREST) ListarEventosGrupo(ctx context.Context, e EntradaListarEventosGrupo) (ListaEventosGrupo, error) {
	q := url.Values{}
	if e.GrupoJID != "" {
		q.Set("group_jid", e.GrupoJID)
	}
	if e.IncluirCancelados {
		q.Set("include_canceled", "true")
	}
	if u := unixOpcional(e.InicioApos); u != 0 {
		q.Set("starts_after", strconv.FormatInt(u, 10))
	}
	if u := unixOpcional(e.InicioAntes); u != 0 {
		q.Set("starts_before", strconv.FormatInt(u, 10))
	}
	if e.Limite != 0 {
		q.Set("limit", strconv.Itoa(e.Limite))
	}
	if e.Cursor != "" {
		q.Set("cursor", e.Cursor)
	}
	path := "/api/v1/instances/" + url.PathEscape(e.InstanciaID) + "/group-events"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	_, corpo, err := c.requisicao(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return ListaEventosGrupo{}, err
	}
	var res struct {
		Events     []groupEventResp `json:"events"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(corpo, &res); err != nil {
		return ListaEventosGrupo{}, fmt.Errorf("syncz: desserializar eventos de grupo: %w", err)
	}
	out := ListaEventosGrupo{Eventos: make([]EventoGrupo, 0, len(res.Events)), ProximoCursor: res.NextCursor}
	for _, ev := range res.Events {
		out.Eventos = append(out.Eventos, eventoGrupoFromResp(ev))
	}
	return out, nil
}

// ListarEnquetes (REST) consulta GET .../polls.
func (c *clienteREST) ListarEnquetes(ctx context.Context, e EntradaListarEnquetes) (ListaEnquetes, error) {
	q := url.Values{}
	if e.GrupoJID != "" {
		q.Set("group_jid", e.GrupoJID)
	}
	if e.IncluirEncerradas {
		q.Set("include_closed", "true")
	}
	if e.Limite != 0 {
		q.Set("limit", strconv.Itoa(e.Limite))
	}
	if e.Cursor != "" {
		q.Set("cursor", e.Cursor)
	}
	path := "/api/v1/instances/" + url.PathEscape(e.InstanciaID) + "/polls"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	_, corpo, err := c.requisicao(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return ListaEnquetes{}, err
	}
	var res struct {
		Polls      []pollResp `json:"polls"`
		NextCursor string     `json:"next_cursor"`
	}
	if err := json.Unmarshal(corpo, &res); err != nil {
		return ListaEnquetes{}, fmt.Errorf("syncz: desserializar enquetes: %w", err)
	}
	out := ListaEnquetes{Enquetes: make([]Enquete, 0, len(res.Polls)), ProximoCursor: res.NextCursor}
	for _, p := range res.Polls {
		out.Enquetes = append(out.Enquetes, enqueteFromResp(p))
	}
	return out, nil
}

// ListarEventosGrupo (gRPC) consome a rpc ListGroupEvents.
func (c *clienteGRPC) ListarEventosGrupo(ctx context.Context, e EntradaListarEventosGrupo) (ListaEventosGrupo, error) {
	ctx, cancel := c.comPrazo(ctx)
	defer cancel()
	resp, err := c.cli.ListGroupEvents(ctx, &synczv1.ListGroupEventsRequest{
		InstanceId:      e.InstanciaID,
		GroupJid:        e.GrupoJID,
		IncludeCanceled: e.IncluirCancelados,
		StartsAfter:     unixOpcional(e.InicioApos),
		StartsBefore:    unixOpcional(e.InicioAntes),
		Limit:           int32(e.Limite),
		Cursor:          e.Cursor,
	})
	if err != nil {
		return ListaEventosGrupo{}, mapearErroGRPC(err)
	}
	out := ListaEventosGrupo{Eventos: make([]EventoGrupo, 0, len(resp.GetEvents())), ProximoCursor: resp.GetNextCursor()}
	for _, ev := range resp.GetEvents() {
		out.Eventos = append(out.Eventos, eventoGrupoFromProto(ev))
	}
	return out, nil
}

// ListarEnquetes (gRPC) consome a rpc ListPolls.
func (c *clienteGRPC) ListarEnquetes(ctx context.Context, e EntradaListarEnquetes) (ListaEnquetes, error) {
	ctx, cancel := c.comPrazo(ctx)
	defer cancel()
	resp, err := c.cli.ListPolls(ctx, &synczv1.ListPollsRequest{
		InstanceId:    e.InstanciaID,
		GroupJid:      e.GrupoJID,
		IncludeClosed: e.IncluirEncerradas,
		Limit:         int32(e.Limite),
		Cursor:        e.Cursor,
	})
	if err != nil {
		return ListaEnquetes{}, mapearErroGRPC(err)
	}
	out := ListaEnquetes{Enquetes: make([]Enquete, 0, len(resp.GetPolls())), ProximoCursor: resp.GetNextCursor()}
	for _, p := range resp.GetPolls() {
		out.Enquetes = append(out.Enquetes, enqueteFromProto(p))
	}
	return out, nil
}

// cursorDuble é o deslocamento na listagem ordenada do Dublê. O servidor usa cursor opaco de instante e id; o Dublê
// não precisa disso, então o cursor é só a posição. Cursor fora desse formato vira a primeira página, como no servidor.
func cursorDuble(cursor string) int {
	n, err := strconv.Atoi(cursor)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// fatiaDuble corta a página e devolve o cursor da próxima ("" quando não há mais).
func fatiaDuble(total, cursor, limite int) (ini, fim int, proximo string) {
	ini = cursor
	if ini > total {
		ini = total
	}
	fim = ini + limite
	if fim >= total {
		return ini, total, ""
	}
	return ini, fim, strconv.Itoa(fim)
}

// ListarEventosGrupo (Dublê) aplica as regras do servidor: filtro por instância, grupo, cancelados e intervalo de
// início (fechado), ordem do mais recente para o mais antigo e corte por página.
func (s *sandboxCliente) ListarEventosGrupo(_ context.Context, e EntradaListarEventosGrupo) (ListaEventosGrupo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checarErro(); err != nil {
		return ListaEventosGrupo{}, err
	}
	var todos []EventoGrupo
	for _, ev := range s.eventosGrupo {
		if ev.InstanciaID != e.InstanciaID || (e.GrupoJID != "" && ev.GrupoJID != e.GrupoJID) {
			continue
		}
		if ev.Cancelado && !e.IncluirCancelados {
			continue
		}
		if u := unixOpcional(e.InicioApos); u != 0 && ev.Inicio.Unix() < u {
			continue
		}
		if u := unixOpcional(e.InicioAntes); u != 0 && ev.Inicio.Unix() > u {
			continue
		}
		todos = append(todos, *ev)
	}
	sort.Slice(todos, func(i, j int) bool {
		if !todos[i].Inicio.Equal(todos[j].Inicio) {
			return todos[i].Inicio.After(todos[j].Inicio)
		}
		return todos[i].EventoID > todos[j].EventoID
	})
	ini, fim, proximo := fatiaDuble(len(todos), cursorDuble(e.Cursor), limiteListagem(e.Limite))
	return ListaEventosGrupo{Eventos: append([]EventoGrupo{}, todos[ini:fim]...), ProximoCursor: proximo}, nil
}

// ListarEnquetes (Dublê) aplica as mesmas regras de ListarEventosGrupo, com a criação da enquete como ordem.
func (s *sandboxCliente) ListarEnquetes(_ context.Context, e EntradaListarEnquetes) (ListaEnquetes, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checarErro(); err != nil {
		return ListaEnquetes{}, err
	}
	var todas []Enquete
	for _, enq := range s.enquetes {
		if enq.InstanciaID != e.InstanciaID || (e.GrupoJID != "" && enq.GrupoJID != e.GrupoJID) {
			continue
		}
		if enq.Encerrada && !e.IncluirEncerradas {
			continue
		}
		todas = append(todas, *enq)
	}
	sort.Slice(todas, func(i, j int) bool {
		if !todas[i].CriadaEm.Equal(todas[j].CriadaEm) {
			return todas[i].CriadaEm.After(todas[j].CriadaEm)
		}
		return todas[i].PollID > todas[j].PollID
	})
	ini, fim, proximo := fatiaDuble(len(todas), cursorDuble(e.Cursor), limiteListagem(e.Limite))
	return ListaEnquetes{Enquetes: append([]Enquete{}, todas[ini:fim]...), ProximoCursor: proximo}, nil
}
