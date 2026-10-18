// Package engine implementa el motor de cerca de Llull: un índex invertit en
// memòria basat en un trie de prefixos, amb cerca per text complet, fuzzy
// matching (distància de Levenshtein), ranking ponderat i persistència BoltDB.
//
// El motor és thread-safe (sync.RWMutex): lectures concurrents i escriptures
// serialitzades. Cada índex té el seu propi trie i la seva persistència.
package engine

import (
	"sync"
	"time"
)

// IndexPayload és l'entrada del contracte d'indexació. Es rep tant per l'API
// (POST /v1/{index}/index) com pels connectors de dades i el worker pool.
type IndexPayload struct {
	// ID identifica el document dins de l'índex; reindexar el mateix ID
	// substitueix el document anterior.
	ID string `json:"id"`
	// Action és "INDEX" (per defecte) o "DELETE".
	Action string `json:"action"`
	// Fields són els camps indexables i recuperables del document
	// (p.ex. title, content, path, folder, weight).
	Fields map[string]interface{} `json:"fields,omitempty"`
	// UpdatedAt és la marca temporal del document (epoch segons), opcional.
	UpdatedAt int64 `json:"updated_at,omitempty"`
}

// SearchEngine és un índex de cerca in-memory sobre un trie de prefixos.
// El zero value NO és usable: cal crear-lo amb NewSearchEngine.
type SearchEngine struct {
	mu          sync.RWMutex
	Root        *TrieNode
	Metadata    map[string]DocMetadata
	docCount    int64
	persistPath string
	startedAt   time.Time
	dataSource  string
	dirty       bool
}

// NewSearchEngine crea un índex de cerca buit. `dataSource` és una etiqueta
// informativa sobre l'origen de les dades (p.ex. el nom de l'índex).
func NewSearchEngine(dataSource string) *SearchEngine {
	return &SearchEngine{
		Root:       newTrieNode(),
		Metadata:   make(map[string]DocMetadata),
		startedAt:  time.Now(),
		dataSource: dataSource,
	}
}

// IndexDocument indexa (o reindexa) un document: extreu els tokens de tots els
// camps string, els insereix al trie i guarda la metadada. Si l'ID ja existeix,
// en treu primer la versió anterior del trie (update in-place).
func (se *SearchEngine) IndexDocument(payload IndexPayload) {
	se.mu.Lock()
	defer se.mu.Unlock()

	weight := 0.0
	if w, ok := payload.Fields["weight"]; ok {
		switch v := w.(type) {
		case float64:
			weight = v
		case int:
			weight = float64(v)
		}
	}

	meta := DocMetadata{
		Fields: payload.Fields,
		Weight: weight,
	}

	oldMeta, exists := se.Metadata[payload.ID]
	if exists {
		se.removeDocFromTrie(oldMeta, payload.ID)
	}

	se.Metadata[payload.ID] = meta

	for _, value := range payload.Fields {
		if str, ok := value.(string); ok && str != "" {
			tokens := tokenize(str)
			uniqueTokens := make(map[string]struct{})
			for _, token := range tokens {
				uniqueTokens[token] = struct{}{}
			}
			for token := range uniqueTokens {
				insertIntoTrie(se.Root, token, payload.ID)
			}
		}
	}

	se.docCount++
	se.dirty = true
}

// DeleteDocument elimina un document de l'índex: el treu del trie i de la
// metadada. Si l'ID no existeix, no fa res (idempotent).
func (se *SearchEngine) DeleteDocument(id string) {
	se.mu.Lock()
	defer se.mu.Unlock()

	meta, exists := se.Metadata[id]
	if !exists {
		return
	}

	se.removeDocFromTrie(meta, id)
	delete(se.Metadata, id)
	se.docCount--
	se.dirty = true
}

// removeDocFromTrie treu les referències d'un document de tots els tokens del trie.
func (se *SearchEngine) removeDocFromTrie(meta DocMetadata, id string) {
	for _, value := range meta.Fields {
		if str, ok := value.(string); ok && str != "" {
			tokens := tokenize(str)
			uniqueTokens := make(map[string]struct{})
			for _, token := range tokens {
				uniqueTokens[token] = struct{}{}
			}
			for token := range uniqueTokens {
				removeFromTrie(se.Root, token, id)
			}
		}
	}
}

// Search executa una cerca: tokenitza la query, busca al trie per prefix (i
// fuzzy si s'activa), aplica el ranking ponderat i paginació, i retorna la
// resposta paginada. Consulta thread-safe.
func (se *SearchEngine) Search(req SearchRequest) PaginatedResponse {
	if se == nil {
		return PaginatedResponse{
			Hits:        []SearchResult{},
			Results:     []SearchResult{},
			TotalHits:   0,
			Page:        req.Page,
			HitsPerPage: req.HitsPerPage,
			Query:       req.Query,
		}
	}
	se.mu.RLock()
	defer se.mu.RUnlock()

	tokens := tokenize(req.Query)
	if len(tokens) == 0 {
		return PaginatedResponse{
			Hits:        []SearchResult{},
			Results:     []SearchResult{},
			TotalHits:   0,
			Page:        req.Page,
			HitsPerPage: req.HitsPerPage,
			Query:       req.Query,
		}
	}

	var matchedIDs []string
	matchedIDs = searchMultiToken(se.Root, tokens)

	if req.Fuzzy && len(matchedIDs) < 10 {
		fuzzyIDs := fuzzySearch(se.Root, req.Query, maxFuzzyDistance)
		combined := make(map[string]struct{})
		for _, id := range matchedIDs {
			combined[id] = struct{}{}
		}
		for _, id := range fuzzyIDs {
			combined[id] = struct{}{}
		}
		matchedIDs = make([]string, 0, len(combined))
		for id := range combined {
			matchedIDs = append(matchedIDs, id)
		}
	}

	return rankResults(matchedIDs, req, se.Metadata, tokens)
}

// DocCount retorna el nombre de documents indexats.
func (se *SearchEngine) DocCount() int64 {
	if se == nil {
		return 0
	}
	se.mu.RLock()
	defer se.mu.RUnlock()
	return se.docCount
}

// Uptime retorna el temps transcorregut des de la creació (o darrer reset) de l'índex.
func (se *SearchEngine) Uptime() time.Duration {
	if se == nil {
		return 0
	}
	return time.Since(se.startedAt)
}

// DataSource retorna l'etiqueta de l'origen de dades de l'índex.
func (se *SearchEngine) DataSource() string {
	if se == nil {
		return ""
	}
	return se.dataSource
}

// SetIndexName actualitza l'etiqueta de l'índex i reinicia el rellotge d'uptime.
func (se *SearchEngine) SetIndexName(name string) {
	se.mu.Lock()
	defer se.mu.Unlock()
	se.dataSource = name
	se.startedAt = time.Now()
}

// SetPersistPath estableix la ruta del fitxer BoltDB de persistència.
func (se *SearchEngine) SetPersistPath(path string) {
	se.mu.Lock()
	defer se.mu.Unlock()
	se.persistPath = path
}

// PersistPath retorna la ruta del fitxer BoltDB de persistència.
func (se *SearchEngine) PersistPath() string {
	se.mu.RLock()
	defer se.mu.RUnlock()
	return se.persistPath
}

// Dirty informa si l'índex té canvis no persistits des del darrer save.
func (se *SearchEngine) Dirty() bool {
	se.mu.RLock()
	defer se.mu.RUnlock()
	return se.dirty
}

// MarkClean marca l'índex com a persistit (reset del flag dirty).
func (se *SearchEngine) MarkClean() {
	se.mu.Lock()
	defer se.mu.Unlock()
	se.dirty = false
}
