package messages

import (
	"sync"
)

type Inbox struct {
	rooms     *roomStore
	ingressMu sync.Mutex
}

const MaxEventBytes = 256 << 10
