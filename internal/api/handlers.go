// Package api exposa el motor de Llull com a API HTTP (chi router + CORS):
// cerca per GET, indexació/desindexació per POST i health/indices.
//
//	GET    /v1/health
//	GET    /v1/indices
//	GET    /v1/{index}/search?q=...
//	POST   /v1/{index}/index          { id, action: "INDEX"|"DELETE", fields }
//	DELETE /v1/{index}/documents/{id}
//
// Els endpoints d'escriptura exigeixen `Authorization: Bearer <authToken>`.
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"time"

	"github.com/2mes4/llull/internal/engine"
	"github.com/2mes4/llull/internal/logging"
	"github.com/2mes4/llull/internal/worker"
)

// Handlers agrupa les dependències dels endpoints HTTP: el gestor d'índexs, el
// worker pool d'indexació asíncrona, el token d'autenticació i el prefix de tenant.
type Handlers struct {
	manager      *engine.IndexManager
	pool         *worker.Pool
	authToken    string
	startedAt    time.Time
	tenantPrefix string
}

// NewHandlers construeix els handlers HTTP de l'API.
func NewHandlers(mgr *engine.IndexManager, pool *worker.Pool, authToken string, tenantPrefix string) *Handlers {
	return &Handlers{
		manager:      mgr,
		pool:         pool,
		authToken:    authToken,
		startedAt:    time.Now(),
		tenantPrefix: tenantPrefix,
	}
}

// resolveIndex resol el nom d'índex d'una petició: el paràmetre de ruta `{index}`,
// o l'índex per defecte si buit, prefixat amb el tenant (header X-Tenant o el
// tenantPrefix configurat) per a multi-tenant.
func (h *Handlers) resolveIndex(r *http.Request) string {
	idx := r.PathValue("index")
	if idx == "" {
		idx = h.manager.DefaultIndex()
	}
	prefix := r.Header.Get("X-Tenant")
	if prefix == "" {
		prefix = h.tenantPrefix
	}
	if prefix != "" {
		idx = prefix + "-" + idx
	}
	return idx
}

// Health respon amb l'estat del servei: docs indexats, índexs carregats,
// cua del worker pool i ús de memòria.
func (h *Handlers) Health(w http.ResponseWriter, r *http.Request) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	indices := h.manager.ListIndices()
	totalDocs := int64(0)
	indexInfo := make(map[string]map[string]interface{})
	for _, name := range indices {
		count, loaded := h.manager.IndexInfo(name)
		indexInfo[name] = map[string]interface{}{
			"docs":   count,
			"loaded": loaded,
		}
		totalDocs += count
	}

	traceID, spanID := logging.TraceFromContext(r.Context())
	logging.Emit("info", "health check", traceID, spanID, &logging.Fields{
		Action: &logging.Action{Type: "tool_execution", Name: "health"},
	})

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":          "ok",
		"docs_indexed":    totalDocs,
		"data_source":     "seed",
		"default_index":   h.manager.DefaultIndex(),
		"indices":         indexInfo,
		"queue_length":    h.pool.QueueLen(),
		"goroutines":      runtime.NumGoroutine(),
		"memory_mb":       fmt.Sprintf("%.1f", float64(m.Alloc)/1024/1024),
		"total_memory_mb": fmt.Sprintf("%.1f", float64(m.Sys)/1024/1024),
		"uptime_sec":      int(h.startedAt.Unix()),
	})
}

// Indices llista tots els índexs coneguts amb el seu nombre de documents i
// estat de càrrega.
func (h *Handlers) Indices(w http.ResponseWriter, r *http.Request) {
	indices := h.manager.ListIndices()
	info := make(map[string]map[string]interface{})
	for _, name := range indices {
		count, loaded := h.manager.IndexInfo(name)
		info[name] = map[string]interface{}{
			"docs":   count,
			"loaded": loaded,
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"indices":       info,
		"default_index": h.manager.DefaultIndex(),
	})
}

// Index indexa o desindexa un document (action "INDEX"|"DELETE") a l'índex de
// la petició. Requereix el Bearer token. Retorna 202 Accepted.
func (h *Handlers) Index(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	idx := h.resolveIndex(r)

	authHeader := r.Header.Get("Authorization")
	expected := fmt.Sprintf("Bearer %s", h.authToken)
	if authHeader != expected {
		traceID, spanID := logging.TraceFromContext(r.Context())
		logging.Emit("warn", "unauthorized index attempt", traceID, spanID, &logging.Fields{
			Action: &logging.Action{Type: "tool_execution", Name: "index"},
		})
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	var payload engine.IndexPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		traceID, spanID := logging.TraceFromContext(r.Context())
		logging.Emit("warn", "invalid index payload", traceID, spanID, &logging.Fields{
			Action: &logging.Action{Type: "tool_execution", Name: "index"},
		})
		http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
		return
	}

	if payload.ID == "" {
		traceID, spanID := logging.TraceFromContext(r.Context())
		logging.Emit("warn", "index payload missing id", traceID, spanID, &logging.Fields{
			Action: &logging.Action{Type: "tool_execution", Name: "index"},
		})
		http.Error(w, `{"error":"missing id"}`, http.StatusBadRequest)
		return
	}

	if payload.Action == "" {
		payload.Action = "INDEX"
	}

	eng := h.manager.GetOrCreateIndex(idx)
	if payload.Action == "INDEX" {
		eng.IndexDocument(payload)
	} else if payload.Action == "DELETE" {
		eng.DeleteDocument(payload.ID)
	}

	actionName := "index"
	if payload.Action == "DELETE" {
		actionName = "deleteDocument"
	}
	traceID, spanID := logging.TraceFromContext(r.Context())
	logging.Emit("info", "document "+actionName, traceID, spanID, &logging.Fields{
		Action:    &logging.Action{Type: "tool_execution", Name: actionName},
		LatencyMs: time.Since(start).Milliseconds(),
		Namespace: h.tenantPrefix,
		Extra: map[string]interface{}{
			"doc_id": payload.ID,
			"index":  idx,
		},
	})

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(map[string]string{"status": "ok", "index": idx})
}

// DeleteDocument elimina un document per ID (endpoint dedicat, equivalent a
// l'action "DELETE" del POST /index).
func (h *Handlers) DeleteDocument(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	idx := h.resolveIndex(r)
	docID := r.PathValue("id")

	if docID == "" {
		http.Error(w, `{"error":"missing id"}`, http.StatusBadRequest)
		return
	}

	authHeader := r.Header.Get("Authorization")
	expected := fmt.Sprintf("Bearer %s", h.authToken)
	if authHeader != expected {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	eng := h.manager.GetOrCreateIndex(idx)
	eng.DeleteDocument(docID)

	traceID, spanID := logging.TraceFromContext(r.Context())
	logging.Emit("info", "document deleted", traceID, spanID, &logging.Fields{
		Action:    &logging.Action{Type: "tool_execution", Name: "deleteDocument"},
		LatencyMs: time.Since(start).Milliseconds(),
		Namespace: h.tenantPrefix,
		Extra: map[string]interface{}{
			"doc_id": docID,
			"index":  idx,
		},
	})

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok", "index": idx})
}

// Search executa una cerca a l'índex de la petició (GET ?q=) i retorna la
// resposta paginada amb els hits ordenats per score.
func (h *Handlers) Search(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	idx := h.resolveIndex(r)
	query := r.URL.Query().Get("q")

	if query == "" {
		traceID, spanID := logging.TraceFromContext(r.Context())
		logging.Emit("info", "empty search query", traceID, spanID, &logging.Fields{
			Action: &logging.Action{Type: "tool_execution", Name: "search"},
		})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(engine.PaginatedResponse{
			Hits:        []engine.SearchResult{},
			Results:     []engine.SearchResult{},
			TotalHits:   0,
			Page:        1,
			HitsPerPage: 10,
			Query:       "",
		})
		return
	}

	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	hitsPerPage, _ := strconv.Atoi(r.URL.Query().Get("hits_per_page"))
	useWeight := r.URL.Query().Get("use_weight") == "true"
	weightImpact, _ := strconv.ParseFloat(r.URL.Query().Get("weight_impact"), 64)
	fuzzy := r.URL.Query().Get("fuzzy") == "true"

	eng := h.manager.GetIndex(idx)
	if eng == nil {
		eng = h.manager.GetOrCreateIndex(idx)
	}

	req := engine.SearchRequest{
		Query:        query,
		UseWeight:    useWeight,
		WeightImpact: weightImpact,
		Page:         page,
		HitsPerPage:  hitsPerPage,
		Fuzzy:        fuzzy,
	}

	result := eng.Search(req)
	result.QueryTime = time.Since(start).Microseconds()
	result.Index = idx

	traceID, spanID := logging.TraceFromContext(r.Context())
	logging.Emit("info", "search completed", traceID, spanID, &logging.Fields{
		Action:    &logging.Action{Type: "tool_execution", Name: "search"},
		LatencyMs: time.Since(start).Milliseconds(),
		Namespace: h.tenantPrefix,
		Extra: map[string]interface{}{
			"index":         idx,
			"query":         query,
			"total_hits":    result.TotalHits,
			"query_time_us": result.QueryTime,
		},
	})

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

// IndexHandlerLegacy manté compatibilitat amb l'endpoint sense {index} (índex per defecte).
func (h *Handlers) IndexHandlerLegacy(w http.ResponseWriter, r *http.Request) {
	idx := h.manager.DefaultIndex()
	eng := h.manager.GetOrCreateIndex(idx)

	authHeader := r.Header.Get("Authorization")
	expected := fmt.Sprintf("Bearer %s", h.authToken)
	if authHeader != expected {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	var payload engine.IndexPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
		return
	}

	if payload.ID == "" {
		http.Error(w, `{"error":"missing id"}`, http.StatusBadRequest)
		return
	}

	if payload.Action == "" {
		payload.Action = "INDEX"
	}

	if payload.Action == "INDEX" {
		eng.IndexDocument(payload)
	} else if payload.Action == "DELETE" {
		eng.DeleteDocument(payload.ID)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(map[string]string{"status": "ok", "index": idx})
}
