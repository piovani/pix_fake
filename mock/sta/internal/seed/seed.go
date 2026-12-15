package seed

import (
	"context"
)

var AllowedIPs = map[string][]string{
	"00038166": {"127.0.0.1", "::1"},
	"99000001": {"127.0.0.1", "::1"},
	"99000002": {"127.0.0.1", "::1"},
	"99000003": {"127.0.0.1", "::1"},
}

type IPStore interface {
	AddIP(ctx context.Context, ispb, ip string) (bool, error)
}

func Apply(ctx context.Context, store IPStore) (added int, err error) {
	for ispb, ips := range AllowedIPs {
		for _, ip := range ips {
			ok, err := store.AddIP(ctx, ispb, ip)
			if err != nil {
				return added, err
			}
			if ok {
				added++
			}
		}
	}
	return added, nil
}
