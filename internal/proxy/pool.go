package proxy

import (
	"sync"
)

const bufferSize = 32 * 1024

type bufferPool struct {
	pool *sync.Pool
}

func (p *bufferPool) Get() []byte {
	b, ok := p.pool.Get().([]byte)
	if !ok || cap(b) < bufferSize {
		return make([]byte, bufferSize)
	}
	return b[:bufferSize]
}

func (p *bufferPool) Put(b []byte) {
	if cap(b) < bufferSize {
		return
	}
	p.pool.Put(b[:bufferSize])
}

var sharedBufferPool = &bufferPool{
	pool: &sync.Pool{
		New: func() any {
			return make([]byte, bufferSize)
		},
	},
}
