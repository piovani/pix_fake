package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
)

// Every operation of the wallet can be driven from the page: the list comes from the gRPC contract itself, so an RPC
// added to the wallet shows up here with no change to the simulator.

type operation struct {
	Service string         `json:"service"`
	Method  string         `json:"method"`
	Request map[string]any `json:"request"` // the request with every field empty, to be filled in
}

func walletServices() []protoreflect.ServiceDescriptor {
	var out []protoreflect.ServiceDescriptor
	protoregistry.GlobalFiles.RangeFilesByPackage("wallet.v1", func(f protoreflect.FileDescriptor) bool {
		for i := range f.Services().Len() {
			out = append(out, f.Services().Get(i))
		}
		return true
	})
	slices.SortFunc(out, func(a, b protoreflect.ServiceDescriptor) int {
		return strings.Compare(string(a.Name()), string(b.Name()))
	})
	return out
}

func template(m protoreflect.MessageDescriptor) map[string]any {
	out := map[string]any{}
	for i := range m.Fields().Len() {
		f := m.Fields().Get(i)
		// of the alternatives of a oneof only one may be sent
		if o := f.ContainingOneof(); o != nil && !o.IsSynthetic() && o.Fields().Get(0) != f {
			continue
		}
		var v any
		switch {
		case f.IsList():
			v = []any{}
		case f.IsMap():
			v = map[string]any{}
		case f.Kind() == protoreflect.MessageKind:
			continue // timestamps and the like: left out
		case f.Kind() == protoreflect.EnumKind:
			values := f.Enum().Values()
			v = string(values.Get(min(1, values.Len()-1)).Name())
		case f.Kind() == protoreflect.BoolKind:
			v = false
		case f.Kind() == protoreflect.StringKind, f.Kind() == protoreflect.BytesKind:
			v = ""
		default:
			v = 0
		}
		out[string(f.Name())] = v
	}
	return out
}

func (s *sim) operations(w http.ResponseWriter, _ *http.Request) {
	var out []operation
	for _, svc := range walletServices() {
		for i := range svc.Methods().Len() {
			m := svc.Methods().Get(i)
			out = append(out, operation{Service: string(svc.Name()), Method: string(m.Name()), Request: template(m.Input())})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *sim) operate(w http.ResponseWriter, r *http.Request) {
	name := protoreflect.FullName("wallet.v1." + r.PathValue("service") + "." + r.PathValue("method"))
	d, err := protoregistry.GlobalFiles.FindDescriptorByName(name)
	method, ok := d.(protoreflect.MethodDescriptor)
	if err != nil || !ok {
		fail(w, http.StatusNotFound, errors.New("no such operation"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	in, out := dynamicpb.NewMessage(method.Input()), dynamicpb.NewMessage(method.Output())
	if len(body) > 0 {
		if err := protojson.Unmarshal(body, in); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
	}
	ctx, cancel := ctxFor(r)
	defer cancel()
	if err := s.world.Wallet.Invoke(ctx, "/wallet.v1."+r.PathValue("service")+"/"+r.PathValue("method"), in, out); err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, pj(out))
}

// pixOperate forwards a call of the API Pix, as the account: webhooks, charges with a due date, devolutions,
// recurrences and the rest that the wallet serves only there.
func (s *sim) pixOperate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Account string          `json:"account"`
		Method  string          `json:"method"`
		Path    string          `json:"path"`
		Body    json.RawMessage `json:"body"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if !slices.Contains([]string{http.MethodGet, http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete}, in.Method) ||
		!strings.HasPrefix(in.Path, "/") || strings.Contains(in.Path, "..") {
		fail(w, http.StatusBadRequest, errors.New("a method of the API Pix and a path under /api/v2 are needed"))
		return
	}
	ctx, cancel := ctxFor(r)
	defer cancel()
	header := map[string]string{"X-Account-Id": in.Account}
	if len(in.Body) > 0 {
		header["Content-Type"] = "application/json"
	}
	code, out, err := s.call(ctx, in.Method, s.cfg.PixAPI+"/api/v2"+in.Path, in.Body, header)
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	// the page shows the status and the answer as they are, problems included
	answer := map[string]any{"status": code}
	if json.Valid(out) {
		answer["body"] = json.RawMessage(out)
	} else {
		answer["body"] = string(out)
	}
	writeJSON(w, http.StatusOK, answer)
}
