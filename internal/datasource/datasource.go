// Package datasource defineix el contracte dels connectors de dades: Llull
// pot sincronitzar documents des de Firestore (push), PostgreSQL, MySQL i
// MongoDB (poll) cap als índexs de cerca.
package datasource

import "context"

// Document és un document a indexar (ID + camps).
type Document struct {
	ID     string                 `json:"id"`
	Fields map[string]interface{} `json:"fields"`
}

// Event és un canvi de sincronització d'un connector ("INDEX" o "DELETE").
type Event struct {
	Action   string   `json:"action"`
	Document Document `json:"document"`
}

// Config descriu la configuració d'un connector (tipus, connexió, índex
// destinació, camps a indexar, interval de poll, etc.).
type Config struct {
	Type         string            `json:"type"`
	Connection   string            `json:"connection"`
	Index        string            `json:"index"`
	Fields       []string          `json:"fields"`
	WeightField  string            `json:"weight_field"`
	Collection   string            `json:"collection"`
	Options      map[string]string `json:"options"`
	PollInterval string            `json:"poll_interval"`
	BatchSize    int               `json:"batch_size"`
}

// Connector és la interfície que ha d'implementar cada font de dades per
// sincronitzar documents cap a Llull.
type Connector interface {
	// Name retorna l'identificador del connector ("postgres", "mysql", ...).
	Name() string
	// Connect obre la connexió amb la font de dades.
	Connect(ctx context.Context, cfg Config) error
	// Sync recorre els documents de la font i emet un Event per callback.
	Sync(ctx context.Context, callback func(Event)) error
	// Close allibera els recursos de la connexió.
	Close() error
}
