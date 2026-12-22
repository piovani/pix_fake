// Package contract checks responses of the wallet's API Pix against the official OpenAPI (docs/api-pix). Only tests
// import it.
package contract

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
)

const prefix = "/api/v2"

var slashed = regexp.MustCompile(`(pattern: *)(["']?)/(\^.*\$)/(["']?)`)

// Deviations are the requirements of the specification the check does not make, and why.
var Deviations = []struct {
	Schema   string
	Optional []string
	Reason   string
}{
	{"PixConsultados", []string{"cobs"}, "defect of the file: the list it defines is pix"},
	{"RecBase", []string{"retentativa"}, "defect of the file: the property it defines is politicaRetentativa"},
	{"CobsConsultadas", []string{"idCob"}, "defect of the file: no schema defines idCob"},
	{"CobsVConsultadas", []string{"idCob"}, "defect of the file: no schema defines idCob"},
	{"SolicRecBase", []string{"pagador"}, "defect of the file: it defines no pagador, the payer is the destinatario"},
	{"PayloadLocationRecGerada", []string{"tipo"}, "defect of the file: it defines no tipo"},
	{"SolicRecCompleta", []string{"rec"}, "defect of the file: the property it defines is recPayload"},
	{"WebhookCompleto", []string{"cnpj"}, "a webhook of a natural person has no CNPJ"},
	{"DadosRecebedor", []string{"logradouro", "uf", "cep"}, "the wallet keeps no address of its customers, only the city"},
}

func dropRequired(s *openapi3.Schema, field string) bool {
	found := false
	if i := slices.Index(s.Required, field); i >= 0 {
		s.Required, found = slices.Delete(s.Required, i, i+1), true
	}
	for _, list := range []openapi3.SchemaRefs{s.AllOf, s.OneOf, s.AnyOf} {
		for _, ref := range list {
			found = dropRequired(ref.Value, field) || found
		}
	}
	if s.Items != nil {
		found = dropRequired(s.Items.Value, field) || found
	}
	for _, ref := range s.Properties {
		found = dropRequired(ref.Value, field) || found
	}
	return found
}

// dropEnum removes the list of values that holds value, wherever it is under s.
func dropEnum(s *openapi3.Schema, value string) bool {
	if slices.Contains(s.Enum, any(value)) {
		s.Enum = nil
		return true
	}
	found := false
	for _, list := range []openapi3.SchemaRefs{s.AllOf, s.OneOf, s.AnyOf} {
		for _, ref := range list {
			found = dropEnum(ref.Value, value) || found
		}
	}
	if s.Items != nil {
		found = dropEnum(s.Items.Value, value) || found
	}
	for _, ref := range s.Properties {
		found = dropEnum(ref.Value, value) || found
	}
	return found
}

// anyEncerramento finds the encerramento properties under s and turns their oneOf into anyOf.
func anyEncerramento(s *openapi3.Schema) {
	for _, list := range []openapi3.SchemaRefs{s.AllOf, s.OneOf, s.AnyOf} {
		for _, ref := range list {
			anyEncerramento(ref.Value)
		}
	}
	for name, ref := range s.Properties {
		if name == "encerramento" {
			anyForm(ref.Value)
		}
	}
}

// anyForm turns every oneOf under s into anyOf.
func anyForm(s *openapi3.Schema) {
	if len(s.OneOf) > 0 {
		s.AnyOf, s.OneOf = append(s.AnyOf, s.OneOf...), nil
	}
	for _, list := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf} {
		for _, ref := range list {
			anyForm(ref.Value)
		}
	}
	for _, ref := range s.Properties {
		anyForm(ref.Value)
	}
}

// Unserved are the operations of the specification the wallet does not have, and why. A test of pixapi fails on an
// operation that is neither a route nor here.
var Unserved = map[string]string{}

func init() {
	for reason, ops := range map[string][]string{
		"batches of due-date charges are not offered": {"GET /lotecobv", "GET /lotecobv/{id}", "PATCH /lotecobv/{id}", "PUT /lotecobv/{id}"},
		"Pix Automático changes reach the wallet's customers by polling, not by webhook": {
			"GET /webhookrec", "PUT /webhookrec", "DELETE /webhookrec", "GET /webhookcobr", "PUT /webhookcobr", "DELETE /webhookcobr"},
		"a request is only cancelled on the payer's side, which the wallet does over gRPC": {"PATCH /solicrec/{idSolicRec}"},
		"the retries of a Pix Automático charge are asked by the wallet itself":            {"POST /cobr/{txid}/retentativa/{data}"},
	} {
		for _, op := range ops {
			Unserved[op] = reason
		}
	}
}

type Checker struct {
	doc    *openapi3.T
	router routers.Router

	mu   sync.Mutex
	seen map[string]bool // "GET /cob/{txid} 200"
}

func New() (*Checker, error) {
	_, file, _, _ := runtime.Caller(0)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "../../../docs/api-pix/openapi-2.10.0.yaml"))
	if err != nil {
		return nil, err
	}
	// some patterns are written as /^x$/, whose slashes a validator would take as part of the value
	doc, err := openapi3.NewLoader().LoadFromData(slashed.ReplaceAll(raw, []byte("$1$2$3$4")))
	if err != nil {
		return nil, err
	}
	doc.Servers = openapi3.Servers{{URL: prefix}}
	// The payer's side of the payload locations: the wallet serves them at /qr/v2, as signed JWS. Left in, their templates
	// would shadow /rec/{idRec}.
	for _, path := range []string{"/{pixUrlAccessToken}", "/cobv/{pixUrlAccessToken}", "/rec/{recUrlAccessToken}"} {
		if doc.Paths.Value(path) == nil {
			return nil, fmt.Errorf("the OpenAPI no longer has %s", path)
		}
		doc.Paths.Delete(path)
	}
	for _, d := range Deviations {
		schema := doc.Components.Schemas[d.Schema]
		if schema == nil {
			return nil, fmt.Errorf("the OpenAPI no longer has the schema %s", d.Schema)
		}
		for _, field := range d.Optional {
			if !dropRequired(schema.Value, field) {
				return nil, fmt.Errorf("the OpenAPI no longer requires %s.%s", d.Schema, field)
			}
		}
	}
	// Defects of the file: DadosRecebedor also asks for the address next to recebedor, where nothing defines it, and the
	// two forms of retirada require nothing, so a troco matches both.
	// DadosPagadorRec asks next to pagador for the field it defines inside it.
	doc.Components.Schemas["DadosRecebedor"].Value.Required = nil
	doc.Components.Schemas["DadosPagadorRec"].Value.Required = nil
	// An attempt carries the code the payer's side rejected it with, such as AM04, which the list of the file leaves out.
	if !dropEnum(doc.Components.Schemas["CobRTentativas"].Value, "AB10") {
		return nil, fmt.Errorf("the OpenAPI no longer lists the codes of an attempt")
	}
	valor := doc.Components.Schemas["CobValor"].Value.Properties["retirada"].Value
	valor.AnyOf, valor.OneOf = valor.OneOf, nil
	// an encerramento is one of two forms that require nothing, so either matches both
	for _, ref := range doc.Components.Schemas {
		anyEncerramento(ref.Value)
	}
	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		return nil, err
	}
	return &Checker{doc: doc, router: router, seen: map[string]bool{}}, nil
}

// Check validates one response. Anything outside /api/v2 is not the API of the specification.
func (c *Checker) Check(req *http.Request, status int, header http.Header, body []byte) error {
	if !strings.HasPrefix(req.URL.Path, prefix+"/") {
		return nil
	}
	route, params, err := c.router.FindRoute(req)
	if err != nil {
		if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
			return nil
		}
		return fmt.Errorf("%s %s answered %d and is not in the OpenAPI: %w", req.Method, req.URL.Path, status, err)
	}
	op := route.Method + " " + route.Path + " " + strconv.Itoa(status)
	c.mu.Lock()
	c.seen[op] = true
	c.mu.Unlock()
	// The specification leaves out most error statuses (no 500, no 400 on reads); the body is still a problem.
	if status >= 400 && route.Operation.Responses.Status(status) == nil {
		if got := header.Get("Content-Type"); !strings.HasPrefix(got, "application/problem+json") {
			return fmt.Errorf("%s: an error that is not application/problem+json: %q", op, got)
		}
		return nil
	}
	in := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route},
		Status:                 status, Header: header, Body: io.NopCloser(bytes.NewReader(body)),
		Options: &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true},
	}
	if err := openapi3filter.ValidateResponse(context.Background(), in); err != nil {
		return fmt.Errorf("%s: %w\n%.600s", op, err, body)
	}
	return nil
}

// Uncovered are the operations of the OpenAPI no response of was checked with a 2xx status.
func (c *Checker) Uncovered() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for path, item := range c.doc.Paths.Map() {
		for method := range item.Operations() {
			op := method + " " + path + " 2"
			covered := false
			for seen := range c.seen {
				covered = covered || strings.HasPrefix(seen, op)
			}
			if _, unserved := Unserved[method+" "+path]; !covered && !unserved {
				out = append(out, method+" "+path)
			}
		}
	}
	slices.Sort(out)
	return out
}
