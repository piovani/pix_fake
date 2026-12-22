#!/bin/sh
# usage: docker-entrypoint.sh api|worker|<operations command> [args]
# With PKI_MODE=on the certificates made by make setup and make pki-wallet are read from /pki.
set -eu
if [ "${PKI_MODE:-off}" = on ]; then
  export WALLET_PKI_MODE=on WALLET_TLS_CERT=/pki/certs/wallet-pic.pem WALLET_TLS_KEY=/pki/keys/wallet-pic.key \
    WALLET_PIA_CERT=/pki/certs/wallet-pia.pem WALLET_PIA_KEY=/pki/keys/wallet-pia.key WALLET_TLS_ROOTS=/pki/root.pem \
    WALLET_QR_CERT=/pki/wallet-qr-chain.pem WALLET_QR_KEY=/pki/keys/wallet-qr.key \
    WALLET_QR_SIGN_CERT=/pki/wallet-jws-chain.pem WALLET_QR_SIGN_KEY=/pki/keys/wallet-jws.key \
    DICT_BASE_URL="${DICT_BASE_URL:-https://dict-h:8080/api/v2}" SPI_BASE_URL="${SPI_BASE_URL:-https://spi-h:8081/api/v1}"
  export WALLET_STA_URL="${WALLET_STA_URL:-http://sta:8082}" WALLET_QR_HOSTS="spi-h=spi,wallet-h=wallet-api"
else
  export DICT_BASE_URL="${DICT_BASE_URL:-http://dict:8080/api/v2}" SPI_BASE_URL="${SPI_BASE_URL:-http://spi:8081/api/v1}"
  export WALLET_PUBLIC_HOST=localhost:9092
fi
# the seed is idempotent, and the first to connect applies the migrations
if [ "$1" = api ]; then seed; fi
exec "$@"
