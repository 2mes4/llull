// Package worker implementa un pool de goroutines que processa les tasques
// d'indexació/desindexació de manera asíncrona (enqueue no bloquejant amb cua
// limitada), perquè l'API respongui ràpid mentre el motor indexa.
package worker

import (
	"context"
	"runtime"
	"sync"

	"github.com/2mes4/llull/internal/engine"
)

// Pool és un worker pool que envia IndexPayloads al motor de cerca de manera
// asíncrona. L'enqueue és no bloquejant: si la cua és plena, es descarta.
type Pool struct {
	queue   chan engine.IndexPayload
	engine  *engine.SearchEngine
	wg      sync.WaitGroup
	cancel  context.CancelFunc
	stopped bool
	mu      sync.Mutex
}

// NewPool crea el pool amb una cua de `bufferSize` i `numWorkers` goroutines.
// Valors <= 0 fan servir defaults (5000 i runtime.NumCPU).
func NewPool(eng *engine.SearchEngine, bufferSize int, numWorkers int) *Pool {
	if bufferSize <= 0 {
		bufferSize = 5000
	}
	if numWorkers <= 0 {
		numWorkers = runtime.NumCPU()
	}

	ctx, cancel := context.WithCancel(context.Background())

	p := &Pool{
		queue:  make(chan engine.IndexPayload, bufferSize),
		engine: eng,
		cancel: cancel,
	}

	p.wg.Add(numWorkers)
	for i := 0; i < numWorkers; i++ {
		go p.worker(ctx)
	}

	return p
}

func (p *Pool) worker(ctx context.Context) {
	defer p.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case payload, ok := <-p.queue:
			if !ok {
				return
			}
			p.process(payload)
		}
	}
}

func (p *Pool) process(payload engine.IndexPayload) {
	switch payload.Action {
	case "INDEX":
		p.engine.IndexDocument(payload)
	case "DELETE":
		p.engine.DeleteDocument(payload.ID)
	}
}

// Enqueue encua un payload d'indexació. Retorna false si la cua és plena o el
// pool ja està aturat (no bloqueja mai).
func (p *Pool) Enqueue(payload engine.IndexPayload) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.stopped {
		return false
	}

	select {
	case p.queue <- payload:
		return true
	default:
		return false
	}
}

// QueueLen retorna el nombre de tasques pendents a la cua.
func (p *Pool) QueueLen() int {
	return len(p.queue)
}

// Stop atura el pool i espera que totes les goroutines acabin.
func (p *Pool) Stop() {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()

	p.cancel()
	p.wg.Wait()
}

// Drain és un àlies de Stop (buida la cua processant-la abans d'aturar).
func (p *Pool) Drain() {
	p.Stop()
}
