package proxy

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"rtr/internal/manifest"
)

const managePath = "/api/v1/manage"
const maxManageBody = 1 << 20

type manageOperation struct {
	Op         string            `json:"op"`
	UID        string            `json:"uid"`
	Bind       string            `json:"bind"`
	Proxies    []manifest.Proxy  `json:"proxies"`
	Operations []manageOperation `json:"operations"`
}

type manageResult struct {
	Op  string `json:"op"`
	UID string `json:"uid"`
}

type manageError struct {
	Status  int    `json:"-"`
	Message string `json:"error"`
	Index   *int   `json:"index,omitempty"`
}

// @pure
func newManageError(status int, message string) *manageError {
	return &manageError{Status: status, Message: message}
}

func (e *manageError) at(index int) *manageError {
	e.Index = &index
	return e
}

// @pure
func adminHandler(manager *bindingManager, address string) http.Handler {
	localhost := strings.Replace(address, "127.0.0.1:", "localhost:", 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Do not accept requests addressed to an arbitrary hostname (DNS rebinding).
		if r.Host != address && !strings.EqualFold(r.Host, localhost) {
			http.Error(w, "invalid admin host", http.StatusForbidden)
			return
		}
		if r.URL.Path != managePath {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodGet:
			writeManageJSON(w, http.StatusOK, struct {
				Bindings []bindingInfo `json:"bindings"`
			}{manager.list()})
		case http.MethodPost:
			handleManagePost(w, r, manager)
		default:
			w.Header().Set("Allow", "GET, POST")
			writeManageJSON(w, http.StatusMethodNotAllowed, newManageError(http.StatusMethodNotAllowed, "method not allowed"))
		}
	})
}

// @io
func handleManagePost(w http.ResponseWriter, r *http.Request, manager *bindingManager) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		writeManageJSON(w, http.StatusUnsupportedMediaType, newManageError(http.StatusUnsupportedMediaType, "expected Content-Type: application/json"))
		return
	}

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxManageBody))
	decoder.DisallowUnknownFields()
	var request manageOperation
	err = decoder.Decode(&request)
	if err == nil {
		switch err = decoder.Decode(new(json.RawMessage)); err {
		case io.EOF:
			err = nil
		case nil:
			err = errors.New("expected a single JSON object")
		}
	}
	if err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		writeManageJSON(w, status, newManageError(status, err.Error()))
		return
	}

	isBatch := request.Op == "batch"
	operations := []manageOperation{request}
	if isBatch {
		if len(request.Operations) == 0 || request.UID != "" || request.Bind != "" || request.Proxies != nil {
			writeManageJSON(w, http.StatusBadRequest, newManageError(http.StatusBadRequest, "batch requires only a non-empty operations list"))
			return
		}
		operations = request.Operations
	}
	changes := make([]bindingChange, len(operations))
	for i, operation := range operations {
		change, err := operation.change()
		if err != nil {
			problem := newManageError(http.StatusBadRequest, err.Error())
			if isBatch {
				problem.at(i)
			}
			writeManageJSON(w, problem.Status, problem)
			return
		}
		changes[i] = change
	}
	uids, problem := manager.apply(r.Context(), changes)
	if problem != nil {
		if !isBatch {
			problem.Index = nil
		}
		writeManageJSON(w, problem.Status, problem)
		return
	}

	if isBatch {
		results := make([]manageResult, len(operations))
		for i, operation := range operations {
			results[i] = manageResult{Op: operation.Op, UID: uids[i]}
		}
		writeManageJSON(w, http.StatusOK, struct {
			Results []manageResult `json:"results"`
		}{results})
	} else if request.Op == "add" {
		writeManageJSON(w, http.StatusCreated, struct {
			UID string `json:"uid"`
		}{uids[0]})
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

// @pure
func (op manageOperation) change() (bindingChange, error) {
	switch op.Op {
	case "add":
		if op.UID != "" || op.Operations != nil {
			return bindingChange{}, errors.New("add requires only bind and proxies")
		}
		cfg, err := manifest.NormalizeListener(manifest.Listener{Bind: op.Bind, Proxies: op.Proxies})
		if err != nil {
			return bindingChange{}, err
		}
		return bindingChange{add: &cfg}, nil
	case "remove":
		if op.UID == "" || op.Bind != "" || op.Proxies != nil || op.Operations != nil {
			return bindingChange{}, errors.New("remove requires only a uid")
		}
		return bindingChange{remove: op.UID}, nil
	default:
		return bindingChange{}, errors.New("expected an add or remove operation")
	}
}

// @~io
func writeManageJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
