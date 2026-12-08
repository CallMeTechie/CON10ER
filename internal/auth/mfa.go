package auth

import (
	"context"

	"github.com/callmetechie/con10er/internal/store"
)

// HasSecondFactor reports whether the user has set up a second factor.
func (s *Service) HasSecondFactor(_ context.Context, _ store.User) (bool, error) {
	return false, nil
}
