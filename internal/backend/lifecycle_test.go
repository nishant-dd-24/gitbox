package backend_test

import (
	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/backend/container"
)

// Both backends implement the session lifecycle (D-037).
var (
	_ backend.SessionBackend = (*bwrap.Backend)(nil)
	_ backend.SessionBackend = (*container.Backend)(nil)
	_ backend.Sandbox        = (*bwrap.Sandbox)(nil)
	_ backend.Sandbox        = (*container.Sandbox)(nil)
)
