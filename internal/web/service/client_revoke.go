package service

import (
	"crypto/rand"
	"math/big"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/util/common"
)

// Wave-1 clients (Rebecca parity): "Revoke subscription" — regenerate the
// client's subscription token so every previously shared sub link dies at
// once. The new token rides the normal Update funnel, so the client
// record, every inbound's settings JSON and the node snapshots all move
// together; nothing else about the client changes.

const subIDAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomSubID(n int) (string, error) {
	var b strings.Builder
	b.Grow(n)
	max := big.NewInt(int64(len(subIDAlphabet)))
	for i := 0; i < n; i++ {
		idx, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(subIDAlphabet[idx.Int64()])
	}
	return b.String(), nil
}

// RevokeSubscription replaces the client's subId with a fresh random one
// and returns it. The old subId stops resolving immediately (the sub
// service keys lookups on the stored token).
func (s *ClientService) RevokeSubscription(inboundSvc *InboundService, email string) (string, bool, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return "", false, common.NewError("client email is required")
	}
	rec, err := s.GetRecordByEmail(nil, email)
	if err != nil {
		return "", false, err
	}
	newSubID, err := randomSubID(16)
	if err != nil {
		return "", false, err
	}
	// Never hand back the token that was just revoked.
	for newSubID == rec.SubID {
		if newSubID, err = randomSubID(16); err != nil {
			return "", false, err
		}
	}
	updated := *rec.ToClient()
	updated.SubID = newSubID
	needRestart, err := s.Update(inboundSvc, rec.Id, updated, rec.LimitHwid)
	if err != nil {
		return "", needRestart, err
	}
	return newSubID, needRestart, nil
}
