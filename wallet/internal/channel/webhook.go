package channel

import (
	"crypto/tls"

	"pixfake/wallet/internal/platform/config"
	"pixfake/wallet/internal/webhook"
)

// WebhookOptions says where the wallet's webhooks may point. In PKI mode the callbacks present the wallet's channel
// certificate, and receivers may use certificates of the simulated authority.
func WebhookOptions(cfg config.Config) (webhook.Options, error) {
	o := webhook.Options{AllowHTTP: cfg.WebhookAllowHTTP, AllowPrivate: cfg.WebhookAllowPrivate, RetryAfter: cfg.WebhookRetryAfter}
	if cfg.PKIMode != "on" {
		return o, nil
	}
	pair, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
	if err != nil {
		return o, err
	}
	o.Certificate = &pair
	o.Roots, err = rootsOf(cfg.TLSRootsFile)
	return o, err
}
