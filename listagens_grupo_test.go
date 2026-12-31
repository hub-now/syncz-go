package syncz_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	syncz "github.com/hub-now/syncz-go"
	synczv1 "github.com/hub-now/syncz-go/synczv1"
)

// Testes de listagens_grupo.go: ListarEventosGrupo (GET .../group-events) e ListarEnquetes (GET .../polls) nos três
// transportes. pollsClienteREST vem de polls_test.go.

// comListagens descobre a interface opcional das listagens por asserção de tipo, como o SDK manda (ClienteListagensGrupo
// fica fora de Cliente por CA-12). Se o transporte não a implementar, o teste falha.
func comListagens(t *testing.T, cli any) syncz.ClienteListagensGrupo {
	t.Helper()
	l, ok := cli.(syncz.ClienteListagensGrupo)
	if !ok {
		t.Fatalf("%T não implementa ClienteListagensGrupo", cli)
	}
	return l
}

// --- REST ---

func TestListarEventosGrupo_REST(t *testing.T) {
	var query url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/instances/{id}/group-events", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"events": []map[string]any{{
				"event_id": "evt-1", "instance_id": "inst-1", "group_jid": "120@g.us", "title": "Reunião",
				"start_time": 1800000000, "reminder_offset_sec": 600, "is_canceled": true,
			}},
			"next_cursor": "cursor-2",
		})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	res, err := comListagens(t, pollsClienteREST(t, ts)).ListarEventosGrupo(context.Background(), syncz.EntradaListarEventosGrupo{
		InstanciaID:       "inst-1",
		GrupoJID:          "120@g.us",
		IncluirCancelados: true,
		InicioApos:        time.Unix(1700000000, 0),
		InicioAntes:       time.Unix(1900000000, 0),
		Limite:            10,
		Cursor:            "cursor-1",
	})
	if err != nil {
		t.Fatalf("ListarEventosGrupo: %v", err)
	}
	esperado := map[string]string{
		"group_jid":        "120@g.us",
		"include_canceled": "true",
		"starts_after":     "1700000000",
		"starts_before":    "1900000000",
		"limit":            "10",
		"cursor":           "cursor-1",
	}
	for chave, valor := range esperado {
		if got := query.Get(chave); got != valor {
			t.Errorf("query %s = %q, esperava %q", chave, got, valor)
		}
	}
	if len(res.Eventos) != 1 {
		t.Fatalf("eventos = %d, esperava 1", len(res.Eventos))
	}
	ev := res.Eventos[0]
	if ev.EventoID != "evt-1" || ev.Titulo != "Reunião" || !ev.Cancelado {
		t.Errorf("evento mapeado errado: %+v", ev)
	}
	if ev.Inicio.Unix() != 1800000000 || ev.LembreteAntecedencia != 10*time.Minute {
		t.Errorf("início ou lembrete errados: %v, %v", ev.Inicio, ev.LembreteAntecedencia)
	}
	if res.ProximoCursor != "cursor-2" {
		t.Errorf("próximo cursor = %q, esperava cursor-2", res.ProximoCursor)
	}
}

func TestListarEventosGrupo_RESTSemFiltrosNaoMandaQuery(t *testing.T) {
	var queryCrua string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/instances/{id}/group-events", func(w http.ResponseWriter, r *http.Request) {
		queryCrua = r.URL.RawQuery
		_ = json.NewEncoder(w).Encode(map[string]any{"events": []any{}, "next_cursor": ""})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	res, err := comListagens(t, pollsClienteREST(t, ts)).ListarEventosGrupo(context.Background(), syncz.EntradaListarEventosGrupo{InstanciaID: "inst-1"})
	if err != nil {
		t.Fatalf("ListarEventosGrupo: %v", err)
	}
	if queryCrua != "" {
		t.Errorf("sem filtros a query deveria ser vazia, veio %q", queryCrua)
	}
	if len(res.Eventos) != 0 || res.ProximoCursor != "" {
		t.Errorf("resposta vazia errada: %+v", res)
	}
}

func TestListarEnquetes_REST(t *testing.T) {
	var query url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/instances/{id}/polls", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"polls": []map[string]any{{
				"poll_id": "poll-1", "instance_id": "inst-1", "group_jid": "120@g.us", "question": "Qual?",
				"options": []string{"a", "b"}, "selectable_count": 1, "is_closed": true, "created_at": 1800000000,
			}},
			"next_cursor": "",
		})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	res, err := comListagens(t, pollsClienteREST(t, ts)).ListarEnquetes(context.Background(), syncz.EntradaListarEnquetes{
		InstanciaID:       "inst-1",
		GrupoJID:          "120@g.us",
		IncluirEncerradas: true,
		Limite:            5,
	})
	if err != nil {
		t.Fatalf("ListarEnquetes: %v", err)
	}
	if query.Get("include_closed") != "true" || query.Get("limit") != "5" || query.Get("group_jid") != "120@g.us" {
		t.Errorf("query errada: %v", query)
	}
	if len(res.Enquetes) != 1 || res.Enquetes[0].PollID != "poll-1" || !res.Enquetes[0].Encerrada || len(res.Enquetes[0].Opcoes) != 2 {
		t.Errorf("enquete mapeada errada: %+v", res.Enquetes)
	}
}

func TestListarEventosGrupo_REST400ViraErroInvalido(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/instances/{id}/group-events", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"detail": "group_jid: precisa terminar em @g.us"})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	_, err := comListagens(t, pollsClienteREST(t, ts)).ListarEventosGrupo(context.Background(), syncz.EntradaListarEventosGrupo{InstanciaID: "inst-1", GrupoJID: "x"})
	if !errors.Is(err, syncz.ErrInvalido) {
		t.Fatalf("esperava ErrInvalido, obteve: %v", err)
	}
}

// --- gRPC ---

type mockListagensServer struct {
	synczv1.UnimplementedSyncZapServer
	eventosReq  *synczv1.ListGroupEventsRequest
	enquetesReq *synczv1.ListPollsRequest
}

func (m *mockListagensServer) ListGroupEvents(_ context.Context, req *synczv1.ListGroupEventsRequest) (*synczv1.ListGroupEventsResponse, error) {
	m.eventosReq = req
	if req.GetCursor() == "ruim" {
		return nil, status.Error(codes.InvalidArgument, "cursor: invalido")
	}
	return &synczv1.ListGroupEventsResponse{
		Events:     []*synczv1.GroupEvent{{EventId: "evt-g1", GroupJid: req.GetGroupJid(), Title: "Almoço", StartTime: 1800000000}},
		NextCursor: "prox",
	}, nil
}

func (m *mockListagensServer) ListPolls(_ context.Context, req *synczv1.ListPollsRequest) (*synczv1.ListPollsResponse, error) {
	m.enquetesReq = req
	return &synczv1.ListPollsResponse{
		Polls: []*synczv1.Poll{{PollId: "poll-g1", GroupJid: req.GetGroupJid(), Question: "Qual?", Options: []string{"a", "b"}, IsClosed: true}},
	}, nil
}

func listagensClienteGRPC(t *testing.T, srv synczv1.SyncZapServer) syncz.Cliente {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	s := grpc.NewServer()
	synczv1.RegisterSyncZapServer(s, srv)
	go func() { _ = s.Serve(lis) }()
	t.Cleanup(s.Stop)

	conn, err := grpc.DialContext(context.Background(), "bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithInsecure(),
	)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	cli := syncz.NovoClienteGRPCComConn(conn, conn.Close)
	t.Cleanup(func() { _ = cli.Fechar() })
	return cli
}

func TestListarEventosGrupo_GRPC(t *testing.T) {
	srv := &mockListagensServer{}
	cli := listagensClienteGRPC(t, srv)

	res, err := comListagens(t, cli).ListarEventosGrupo(context.Background(), syncz.EntradaListarEventosGrupo{
		InstanciaID:       "inst-1",
		GrupoJID:          "120@g.us",
		IncluirCancelados: true,
		InicioApos:        time.Unix(1700000000, 0),
		InicioAntes:       time.Unix(1900000000, 0),
		Limite:            10,
		Cursor:            "c1",
	})
	if err != nil {
		t.Fatalf("ListarEventosGrupo gRPC: %v", err)
	}
	req := srv.eventosReq
	if req.GetInstanceId() != "inst-1" || req.GetGroupJid() != "120@g.us" || !req.GetIncludeCanceled() ||
		req.GetStartsAfter() != 1700000000 || req.GetStartsBefore() != 1900000000 || req.GetLimit() != 10 || req.GetCursor() != "c1" {
		t.Errorf("requisição gRPC errada: %+v", req)
	}
	if len(res.Eventos) != 1 || res.Eventos[0].EventoID != "evt-g1" || res.Eventos[0].Titulo != "Almoço" {
		t.Errorf("eventos mapeados errados: %+v", res.Eventos)
	}
	if res.ProximoCursor != "prox" {
		t.Errorf("próximo cursor = %q", res.ProximoCursor)
	}
}

func TestListarEventosGrupo_GRPCCursorRuimViraErroInvalido(t *testing.T) {
	cli := listagensClienteGRPC(t, &mockListagensServer{})
	_, err := comListagens(t, cli).ListarEventosGrupo(context.Background(), syncz.EntradaListarEventosGrupo{InstanciaID: "inst-1", Cursor: "ruim"})
	if !errors.Is(err, syncz.ErrInvalido) {
		t.Fatalf("esperava ErrInvalido, obteve: %v", err)
	}
}

func TestListarEnquetes_GRPC(t *testing.T) {
	srv := &mockListagensServer{}
	cli := listagensClienteGRPC(t, srv)

	res, err := comListagens(t, cli).ListarEnquetes(context.Background(), syncz.EntradaListarEnquetes{
		InstanciaID: "inst-1", GrupoJID: "120@g.us", IncluirEncerradas: true, Limite: 3, Cursor: "c2",
	})
	if err != nil {
		t.Fatalf("ListarEnquetes gRPC: %v", err)
	}
	req := srv.enquetesReq
	if req.GetInstanceId() != "inst-1" || req.GetGroupJid() != "120@g.us" || !req.GetIncludeClosed() || req.GetLimit() != 3 || req.GetCursor() != "c2" {
		t.Errorf("requisição gRPC errada: %+v", req)
	}
	if len(res.Enquetes) != 1 || res.Enquetes[0].PollID != "poll-g1" || !res.Enquetes[0].Encerrada {
		t.Errorf("enquetes mapeadas erradas: %+v", res.Enquetes)
	}
}

// --- Dublê ---

func TestListarEventosGrupo_Duble(t *testing.T) {
	ctx := context.Background()
	s := syncz.NovoSandbox()
	base := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

	criar := func(inst, grupo string, inicio time.Time) string {
		t.Helper()
		ev, err := s.CriarEventoGrupo(ctx, syncz.EntradaCriarEventoGrupo{InstanciaID: inst, GrupoJID: grupo, Titulo: "t", Inicio: inicio})
		if err != nil {
			t.Fatalf("CriarEventoGrupo: %v", err)
		}
		return ev.EventoID
	}
	antigo := criar("inst-1", "g1@g.us", base)
	meio := criar("inst-1", "g1@g.us", base.Add(time.Hour))
	recente := criar("inst-1", "g1@g.us", base.Add(2*time.Hour))
	criar("inst-1", "g2@g.us", base.Add(3*time.Hour))
	criar("inst-2", "g1@g.us", base.Add(4*time.Hour))
	if _, err := s.CancelarEventoGrupo(ctx, syncz.EntradaCancelarEventoGrupo{InstanciaID: "inst-1", EventoID: meio}); err != nil {
		t.Fatalf("CancelarEventoGrupo: %v", err)
	}

	// Sem cancelados: só o recente e o antigo do g1 da inst-1, do mais recente para o mais antigo.
	res, err := comListagens(t, s).ListarEventosGrupo(ctx, syncz.EntradaListarEventosGrupo{InstanciaID: "inst-1", GrupoJID: "g1@g.us"})
	if err != nil {
		t.Fatalf("ListarEventosGrupo: %v", err)
	}
	if ids := idsEventos(res.Eventos); len(ids) != 2 || ids[0] != recente || ids[1] != antigo {
		t.Errorf("sem cancelados: ids = %v", ids)
	}

	// Com cancelados entra o do meio, na ordem.
	res, _ = comListagens(t, s).ListarEventosGrupo(ctx, syncz.EntradaListarEventosGrupo{InstanciaID: "inst-1", GrupoJID: "g1@g.us", IncluirCancelados: true})
	if ids := idsEventos(res.Eventos); len(ids) != 3 || ids[0] != recente || ids[1] != meio || ids[2] != antigo {
		t.Errorf("com cancelados: ids = %v", ids)
	}

	// Intervalo fechado: [base+1h, base+2h] com cancelados deixa o meio e o recente.
	res, _ = comListagens(t, s).ListarEventosGrupo(ctx, syncz.EntradaListarEventosGrupo{
		InstanciaID: "inst-1", GrupoJID: "g1@g.us", IncluirCancelados: true,
		InicioApos: base.Add(time.Hour), InicioAntes: base.Add(2 * time.Hour),
	})
	if ids := idsEventos(res.Eventos); len(ids) != 2 || ids[0] != recente || ids[1] != meio {
		t.Errorf("intervalo: ids = %v", ids)
	}

	// Paginação de 1 em 1 com cancelados: três páginas, sem repetir, e a última sem cursor.
	var visto []string
	cursor := ""
	for pagina := 0; pagina < 5; pagina++ {
		res, err = comListagens(t, s).ListarEventosGrupo(ctx, syncz.EntradaListarEventosGrupo{
			InstanciaID: "inst-1", GrupoJID: "g1@g.us", IncluirCancelados: true, Limite: 1, Cursor: cursor,
		})
		if err != nil {
			t.Fatalf("página %d: %v", pagina, err)
		}
		visto = append(visto, idsEventos(res.Eventos)...)
		cursor = res.ProximoCursor
		if cursor == "" {
			break
		}
	}
	if len(visto) != 3 || visto[0] != recente || visto[1] != meio || visto[2] != antigo {
		t.Errorf("paginação: ids = %v", visto)
	}
}

func TestListarEnquetes_Duble(t *testing.T) {
	ctx := context.Background()
	s := syncz.NovoSandbox()
	criar := func() string {
		t.Helper()
		enq, err := s.CriarEnquete(ctx, syncz.EntradaCriarEnquete{InstanciaID: "inst-1", GrupoJID: "g1@g.us", Pergunta: "p", Opcoes: []string{"a", "b"}})
		if err != nil {
			t.Fatalf("CriarEnquete: %v", err)
		}
		return enq.PollID
	}
	aberta1, encerrada, aberta2 := criar(), criar(), criar()
	if _, err := s.EncerrarEnquete(ctx, "inst-1", encerrada); err != nil {
		t.Fatalf("EncerrarEnquete: %v", err)
	}

	res, err := comListagens(t, s).ListarEnquetes(ctx, syncz.EntradaListarEnquetes{InstanciaID: "inst-1", GrupoJID: "g1@g.us"})
	if err != nil {
		t.Fatalf("ListarEnquetes: %v", err)
	}
	if ids := idsEnquetes(res.Enquetes); len(ids) != 2 || !contem(ids, aberta1) || !contem(ids, aberta2) {
		t.Errorf("sem encerradas: ids = %v", ids)
	}

	// Com encerradas e paginação de 2 em 2: duas páginas, as três enquetes uma vez cada.
	var visto []string
	cursor := ""
	for pagina := 0; pagina < 5; pagina++ {
		res, err = comListagens(t, s).ListarEnquetes(ctx, syncz.EntradaListarEnquetes{InstanciaID: "inst-1", GrupoJID: "g1@g.us", IncluirEncerradas: true, Limite: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("página %d: %v", pagina, err)
		}
		visto = append(visto, idsEnquetes(res.Enquetes)...)
		cursor = res.ProximoCursor
		if cursor == "" {
			break
		}
	}
	if len(visto) != 3 || !contem(visto, aberta1) || !contem(visto, encerrada) || !contem(visto, aberta2) {
		t.Errorf("paginação com encerradas: ids = %v", visto)
	}
}

func idsEventos(evs []syncz.EventoGrupo) []string {
	out := make([]string, 0, len(evs))
	for _, ev := range evs {
		out = append(out, ev.EventoID)
	}
	return out
}

func idsEnquetes(enqs []syncz.Enquete) []string {
	out := make([]string, 0, len(enqs))
	for _, enq := range enqs {
		out = append(out, enq.PollID)
	}
	return out
}

func contem(ids []string, alvo string) bool {
	for _, id := range ids {
		if id == alvo {
			return true
		}
	}
	return false
}
