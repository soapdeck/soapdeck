package server

import (
	"net/http"

	"github.com/soapdeck/soapdeck/internal/codegen"
	"github.com/soapdeck/soapdeck/internal/jsonx"
	"github.com/soapdeck/soapdeck/internal/suite"
)

func (s *Server) codeLanguages(w http.ResponseWriter, r *http.Request) {
	langs, err := s.DB.Languages()
	if err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	jsonOut(w, langs)
}

func (s *Server) codeTemplates(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ts, err := s.DB.Templates()
		if err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		jsonOut(w, ts)
	case http.MethodPost:
		var t codegen.Template
		if err := jsonx.Decode(http.MaxBytesReader(w, r.Body, 2<<20), &t); err != nil {
			jsonErr(w, 400, err.Error())
			return
		}
		saved, err := s.DB.SaveTemplate(t)
		if err != nil {
			jsonErr(w, 400, err.Error())
			return
		}
		jsonOut(w, saved)
	case http.MethodDelete:
		if err := s.DB.DeleteTemplate(r.URL.Query().Get("id")); err != nil {
			jsonErr(w, 404, err.Error())
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	default:
		jsonErr(w, 405, "method not allowed")
	}
}

func (s *Server) generateCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		codegen.Input
		Vars  map[string]string `json:"vars"`
		Draft codegen.Template  `json:"draft"`
	}
	if err := jsonx.Decode(http.MaxBytesReader(w, r.Body, 64<<20), &in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	in.Request = suite.ApplyVars(in.Request, in.Vars)
	in.WSDL = suite.Substitute(in.WSDL, in.Vars)
	var out *codegen.Output
	var err error
	if r.URL.Path == "/api/codegen/preview" {
		out, err = in.Draft.Render(in.Input)
	} else {
		out, err = s.DB.Generate(in.Input)
	}
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	jsonOut(w, out)
}
