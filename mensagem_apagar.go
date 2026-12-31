package syncz

// mensagem_apagar.go: ApagarMensagem e EditarMensagem (spec apagar-ou-editar-mensagem, R-24). No REST vão por
// POST /api/v1/instances/{id}/chats/{jid}/messages/{message_id}/revoke e .../edit; no gRPC pelas rpcs RevokeMessage e
// EditMessage; no Dublê validam a entrada e a instância. As recusas do servidor chegam
// como ErrConflito (so_a_propria_mensagem, prazo vencido, so_texto_edita, whatsapp_recusou), ErrNaoEncontrado (a
// mensagem não é desta instância) e ErrSemPermissao (Portão). Quem decide editar quando apagar falha é quem chama.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	synczv1 "github.com/hub-now/syncz-go/synczv1"
)

// EntradaApagarMensagem identifica a mensagem pelo id do WhatsApp (o do envio ou o do message.received) e a conversa.
type EntradaApagarMensagem struct {
	InstanciaID string
	ChatJID     string
	MensagemID  string
	EsperaSincrona
}

// EntradaEditarMensagem é a mensagem e o texto novo (de 1 a 4096 caracteres).
type EntradaEditarMensagem struct {
	InstanciaID string
	ChatJID     string
	MensagemID  string
	Texto       string
	EsperaSincrona
}

// ResultadoAcaoMensagem é a resposta: Acao "revoked" ou "edited". Aceita = a instância é remota e o pedido seguiu
// sem espera (OperacaoID consulta o desfecho).
type ResultadoAcaoMensagem struct {
	MensagemID string
	ChatJID    string
	Acao       string
	Aceita     bool
	OperacaoID string
}

func caminhoDaMensagem(instanciaID, chatJID, mensagemID, acao string, espera EsperaSincrona) string {
	return comWaitQuery(fmt.Sprintf("/api/v1/instances/%s/chats/%s/messages/%s/%s",
		url.PathEscape(instanciaID), url.PathEscape(chatJID), url.PathEscape(mensagemID), acao), espera)
}

func resultadoDaMensagem(resp *http.Response, corpo []byte) (ResultadoAcaoMensagem, error) {
	var r struct {
		MessageID string `json:"message_id"`
		ChatJID   string `json:"chat_jid"`
		Action    string `json:"action"`
		OpID      string `json:"op_id"`
	}
	if err := json.Unmarshal(corpo, &r); err != nil {
		return ResultadoAcaoMensagem{}, fmt.Errorf("syncz: desserializar acao na mensagem: %w", err)
	}
	return ResultadoAcaoMensagem{
		MensagemID: r.MessageID, ChatJID: r.ChatJID, Acao: r.Action,
		Aceita: resp != nil && resp.StatusCode == http.StatusAccepted, OperacaoID: r.OpID,
	}, nil
}

// ApagarMensagem (REST) apaga a mensagem para todos.
func (c *clienteREST) ApagarMensagem(ctx context.Context, e EntradaApagarMensagem) (ResultadoAcaoMensagem, error) {
	if err := validarAlvoMensagem(e.InstanciaID, e.ChatJID, e.MensagemID); err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	resp, corpo, err := c.requisicao(ctx, http.MethodPost, caminhoDaMensagem(e.InstanciaID, e.ChatJID, e.MensagemID, "revoke", e.EsperaSincrona), nil, "")
	if err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	return resultadoDaMensagem(resp, corpo)
}

// EditarMensagem (REST) troca o texto da mensagem.
func (c *clienteREST) EditarMensagem(ctx context.Context, e EntradaEditarMensagem) (ResultadoAcaoMensagem, error) {
	if err := validarEdicao(e); err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	corpo := map[string]any{"text": e.Texto}
	resp, resposta, err := c.requisicao(ctx, http.MethodPost, caminhoDaMensagem(e.InstanciaID, e.ChatJID, e.MensagemID, "edit", e.EsperaSincrona), corpo, "")
	if err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	return resultadoDaMensagem(resp, resposta)
}

// ApagarMensagem (gRPC) apaga a mensagem para todos pela rpc RevokeMessage.
func (c *clienteGRPC) ApagarMensagem(ctx context.Context, e EntradaApagarMensagem) (ResultadoAcaoMensagem, error) {
	if err := validarAlvoMensagem(e.InstanciaID, e.ChatJID, e.MensagemID); err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	ctx, cancel := c.comPrazo(ctx)
	defer cancel()

	wait, timeoutMs := e.protoWait()
	resp, err := c.cli.RevokeMessage(ctx, &synczv1.RevokeMessageRequest{
		InstanceId: e.InstanciaID, ChatJid: e.ChatJID, MessageId: e.MensagemID, Wait: wait, WaitTimeoutMs: timeoutMs,
	})
	if err != nil {
		return ResultadoAcaoMensagem{}, mapearErroGRPC(err)
	}
	return resultadoDoProto(resp), nil
}

// EditarMensagem (gRPC) troca o texto da mensagem pela rpc EditMessage.
func (c *clienteGRPC) EditarMensagem(ctx context.Context, e EntradaEditarMensagem) (ResultadoAcaoMensagem, error) {
	if err := validarEdicao(e); err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	ctx, cancel := c.comPrazo(ctx)
	defer cancel()

	wait, timeoutMs := e.protoWait()
	resp, err := c.cli.EditMessage(ctx, &synczv1.EditMessageRequest{
		InstanceId: e.InstanciaID, ChatJid: e.ChatJID, MessageId: e.MensagemID, Text: e.Texto, Wait: wait, WaitTimeoutMs: timeoutMs,
	})
	if err != nil {
		return ResultadoAcaoMensagem{}, mapearErroGRPC(err)
	}
	return resultadoDoProto(resp), nil
}

func resultadoDoProto(r *synczv1.MessageActionResponse) ResultadoAcaoMensagem {
	return ResultadoAcaoMensagem{
		MensagemID: r.GetMessageId(), ChatJID: r.GetChatJid(), Acao: r.GetAction(),
		Aceita: r.GetStatus() == "accepted", OperacaoID: r.GetOpId(),
	}
}

// ApagarMensagem (Dublê) valida a entrada e a instância e responde como o servidor.
func (s *sandboxCliente) ApagarMensagem(_ context.Context, e EntradaApagarMensagem) (ResultadoAcaoMensagem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checarErro(); err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	if err := validarAlvoMensagem(e.InstanciaID, e.ChatJID, e.MensagemID); err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	if _, ok := s.instancias[e.InstanciaID]; !ok {
		return ResultadoAcaoMensagem{}, novoErroAPI(ErrNaoEncontrado, "instancia nao encontrada")
	}
	return ResultadoAcaoMensagem{MensagemID: e.MensagemID, ChatJID: e.ChatJID, Acao: "revoked"}, nil
}

// EditarMensagem (Dublê) valida a entrada, o texto e a instância e responde como o servidor.
func (s *sandboxCliente) EditarMensagem(_ context.Context, e EntradaEditarMensagem) (ResultadoAcaoMensagem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checarErro(); err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	if err := validarEdicao(e); err != nil {
		return ResultadoAcaoMensagem{}, err
	}
	if _, ok := s.instancias[e.InstanciaID]; !ok {
		return ResultadoAcaoMensagem{}, novoErroAPI(ErrNaoEncontrado, "instancia nao encontrada")
	}
	return ResultadoAcaoMensagem{MensagemID: e.MensagemID, ChatJID: e.ChatJID, Acao: "edited"}, nil
}

func validarAlvoMensagem(instanciaID, chatJID, mensagemID string) error {
	switch {
	case instanciaID == "":
		return novoErroAPI(ErrInvalido, "instancia_id obrigatorio")
	case chatJID == "":
		return novoErroAPI(ErrInvalido, "chat_jid obrigatorio")
	case mensagemID == "":
		return novoErroAPI(ErrInvalido, "message_id obrigatorio")
	}
	return nil
}

// validarEdicao espelha a validação do servidor: alvo completo e texto de 1 a 4096 caracteres, não só espaços.
func validarEdicao(e EntradaEditarMensagem) error {
	if err := validarAlvoMensagem(e.InstanciaID, e.ChatJID, e.MensagemID); err != nil {
		return err
	}
	n := len([]rune(e.Texto))
	if n == 0 || len(strings.TrimSpace(e.Texto)) == 0 {
		return novoErroAPI(ErrInvalido, "text: obrigatorio")
	}
	if n > 4096 {
		return novoErroAPI(ErrInvalido, "text: mais de 4096 caracteres")
	}
	return nil
}
