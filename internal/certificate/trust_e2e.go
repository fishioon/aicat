//go:build e2e

package certificate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fishioon/aicat/internal/osfixture"
)

const TrustSupported = true

func certFingerprint(path string) (string, error) {
	c, err := readCertificate(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(c.Raw)), nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func Remove(ctx context.Context, path string) error {
	fp, err := certFingerprint(path)
	if err != nil {
		return err
	}
	delay := 250 * time.Millisecond
	if err = osfixture.Update(func(s map[string]json.RawMessage) error {
		if osfixture.Bool(s, "holdRemove") {
			delay = 30 * time.Second
		}
		return nil
	}); err != nil {
		return err
	}
	if err = sleepCtx(ctx, delay); err != nil {
		return err
	}
	var result error
	err = osfixture.Update(func(state map[string]json.RawMessage) error {
		if osfixture.Bool(state, "cancelRemove") {
			return ErrCanceled
		}
		if osfixture.Bool(state, "failRemove") {
			return errors.New("test certificate removal failed")
		}
		var installed string
		_ = json.Unmarshal(state["installedCertificate"], &installed)
		if installed == fp {
			state["trusted"] = json.RawMessage("false")
			if osfixture.Bool(state, "failRemoveAfterTrust") {
				result = errors.New("test keychain removal failed after trust revocation")
			} else {
				delete(state, "installedCertificate")
			}
		}
		return nil
	})
	return errors.Join(err, result)
}

func Install(ctx context.Context, path string) error {
	fp, err := certFingerprint(path)
	if err != nil {
		return err
	}
	if err = sleepCtx(ctx, 250*time.Millisecond); err != nil {
		return err
	}
	return osfixture.Update(func(state map[string]json.RawMessage) error {
		if osfixture.Bool(state, "cancelInstall") {
			return ErrCanceled
		}
		if osfixture.Bool(state, "failInstall") {
			return errors.New("test certificate install failed")
		}
		state["installedCertificate"], _ = json.Marshal(fp)
		if !osfixture.Bool(state, "installWithoutTrust") {
			state["trusted"] = json.RawMessage("true")
			state["sslOnly"] = json.RawMessage("false")
		}
		return nil
	})
}

func Trusted(ctx context.Context, path string) (bool, error) {
	fp, err := certFingerprint(path)
	if err != nil {
		return false, err
	}
	var trusted bool
	err = osfixture.Update(func(state map[string]json.RawMessage) error {
		var installed string
		_ = json.Unmarshal(state["installedCertificate"], &installed)
		if osfixture.Bool(state, "failTrustCheck") {
			return errors.New("test trust check failed")
		}
		trusted = osfixture.Bool(state, "trusted") && !osfixture.Bool(state, "sslOnly") && installed == fp
		return nil
	})
	return trusted, err
}
