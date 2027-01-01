package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
)

// Handler serves the same messages as Serve over HTTP. POST /mcp takes one
// JSON-RPC message and answers with one JSON response, or 202 with no body
// for a notification. GET /healthz answers 200. It is stateless: no
// Mcp-Session-Id is issued, and initialize echoes the client's protocol
// version as it does over stdio.
//
// Requests are handled one at a time, because a tool call refreshes the hub
// checkout in place and two refreshes must not run in the same directory.
func (s *Server) Handler() http.Handler {
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("POST /mcp", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var req request
		if err := json.Unmarshal(body, &req); err != nil {
			writeJSON(w, failure(nil, codeParse, "parse error: "+err.Error()))
			return
		}

		mu.Lock()
		resp, respond := s.dispatch(r.Context(), req, false)
		mu.Unlock()
		if !respond {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, resp)
	})
	return mux
}

func writeJSON(w http.ResponseWriter, resp response) {
	data, err := json.Marshal(resp)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}
