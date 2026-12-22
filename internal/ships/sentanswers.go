package ships

import (
	"sync"

	"github.com/jbuffin/admiral/internal/conversation"
)

const maxSentAnswers = 256

type sentAnswer struct {
	request string
	outcome conversation.AnswerOutcome
}

// sentAnswers remembers how Admiral's answers to permission items came out, past the prompt and the server connection.
type sentAnswers struct {
	mu sync.Mutex
	m  map[string]sentAnswer
}

func (a *sentAnswers) put(session, item, request string, outcome conversation.AnswerOutcome) {
	// An answer the server certainly did not take leaves the keys free to give it.
	if outcome.Status == conversation.CannotAnswer && !outcome.Unsure && !outcome.Closed {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.m == nil || len(a.m) >= maxSentAnswers {
		a.m = map[string]sentAnswer{}
	}
	a.m[session+"\x00"+item] = sentAnswer{request, outcome}
}

func (a *sentAnswers) get(session, item string) (sentAnswer, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, ok := a.m[session+"\x00"+item]
	return v, ok
}
