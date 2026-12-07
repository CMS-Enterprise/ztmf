package decoderring

import (
	"context"
	"sync"

	"github.com/CMS-Enterprise/ztmf/backend/internal/secrets"
)

// SecretAPIKey reads the key from the Secrets Manager secret id on first use,
// not at startup, so a missing secret or grant turns the controls off instead of
// stopping the API. reread fetches it again.
func SecretAPIKey(id string) APIKey {
	var (
		mu     sync.Mutex
		secret *secrets.Secret
	)
	return func(ctx context.Context, reread bool) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if secret == nil {
			s, err := secrets.NewSecret(id)
			if err != nil {
				return "", err
			}
			secret = s
		} else if reread {
			if err := secret.Refresh(ctx); err != nil {
				return "", err
			}
		}
		v, err := secret.Value(ctx)
		if err != nil {
			return "", err
		}
		return *v, nil
	}
}
