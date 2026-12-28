package syncz

import (
	"errors"
	"fmt"
	"net/url"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	// ErrNaoEncontrado indica recurso inexistente (HTTP 404 / gRPC NotFound).
	ErrNaoEncontrado = errors.New("syncz: recurso nao encontrado")
	// ErrInvalido indica argumentos inválidos na requisição (HTTP 400 / gRPC InvalidArgument).
	ErrInvalido = errors.New("syncz: argumento invalido")
	// ErrCredencial indica falha de autenticação (HTTP 401 / gRPC Unauthenticated).
	ErrCredencial = errors.New("syncz: credencial invalida ou ausente")
	// ErrSemPermissao indica acesso proibido (HTTP 403 / gRPC PermissionDenied).
	ErrSemPermissao = errors.New("syncz: sem permissao")
	// ErrConflito indica conflito de estado ou duplicidade incompatível (HTTP 409, 412 / gRPC AlreadyExists, FailedPrecondition).
	ErrConflito = errors.New("syncz: conflito")
	// ErrIndisponivel indica serviço indisponível temporariamente (HTTP 503 / gRPC Unavailable).
	ErrIndisponivel = errors.New("syncz: servico indisponivel")
	// ErrConfiguracao indica parâmetros de inicialização do SDK inválidos.
	ErrConfiguracao = errors.New("syncz: erro de configuracao")
	// ErrTransporteNaoSuporta indica que o transporte atual (hoje só o gRPC,
	// ver clienteGRPC.StatusMensagem) não tem operação equivalente para esta
	// chamada do Cliente -- não é erro de rede nem de estado do servidor, é
	// limitação conhecida deste SDK/transporte. Comparável via errors.Is.
	ErrTransporteNaoSuporta = errors.New("syncz: operacao nao suportada neste transporte")
)

// ErroAPI encapsula um erro do SDK preservando a mensagem original do servidor
// e permitindo correspondência com erros sentinela via errors.Is.
type ErroAPI struct {
	Base     error
	Mensagem string
}

func (e *ErroAPI) Error() string {
	if e.Mensagem != "" {
		return fmt.Sprintf("%v: %s", e.Base, e.Mensagem)
	}
	return e.Base.Error()
}

func (e *ErroAPI) Unwrap() error {
	return e.Base
}

func novoErroAPI(base error, mensagem string) error {
	return &ErroAPI{
		Base:     base,
		Mensagem: mensagem,
	}
}

// mapearErroGRPC converte códigos gRPC nos erros sentinela do SDK preservando a mensagem.
func mapearErroGRPC(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}

	msg := st.Message()
	switch st.Code() {
	case codes.NotFound:
		return novoErroAPI(ErrNaoEncontrado, msg)
	case codes.InvalidArgument:
		return novoErroAPI(ErrInvalido, msg)
	case codes.Unauthenticated:
		return novoErroAPI(ErrCredencial, msg)
	case codes.PermissionDenied:
		return novoErroAPI(ErrSemPermissao, msg)
	case codes.AlreadyExists, codes.FailedPrecondition:
		return novoErroAPI(ErrConflito, msg)
	case codes.Unavailable:
		return novoErroAPI(ErrIndisponivel, msg)
	default:
		return err
	}
}

// erroDeTransporte tira a URL de um erro de rede ou de criação de requisição. O *url.Error do http.Client (e o do
// http.NewRequest) repete a URL inteira na mensagem, e a URL de capacidade de mídia é a própria credencial. Mantém a
// operação e a causa (Err), então errors.Is/As seguem funcionando; a URL vira só esquema://host.
func erroDeTransporte(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	// Falha de url.Parse (URL base que não parseia): a causa repete trechos da URL, inclusive a senha do userinfo.
	// A mensagem vira texto fixo; a operação (parse) continua para errors.As.
	if ue.Op == "parse" {
		return &url.Error{Op: ue.Op, URL: "<url oculta>", Err: errURLBaseInvalida}
	}
	semURL := *ue
	semURL.URL = esquemaEHost(ue.URL)
	return &semURL
}

// errURLBaseInvalida é a causa fixa quando a URL base não parseia. Não cita a URL nem a causa do url.Parse.
var errURLBaseInvalida = errors.New("URL base invalida: confira a URL base (BaseURL) da configuracao")

// esquemaEHost devolve só esquema://host da URL; se nem ela parseia, não há o que mostrar com segurança.
func esquemaEHost(bruta string) string {
	u, err := url.Parse(bruta)
	if err != nil || u.Host == "" {
		return "<url oculta>"
	}
	return u.Scheme + "://" + u.Host
}
