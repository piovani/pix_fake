#!/usr/bin/env bash
# Integration guide, section 5: register and remove a key.
source "$(dirname "$0")/lib.sh"

key=$(wallet KeyService RegisterKey "{\"account_id\":\"$ANA\",\"type\":\"KEY_TYPE_EVP\",\"request_id\":\"$(uuid)\"}" | jq -er .key.key)
wallet KeyService ListKeys "{\"account_id\":\"$ANA\"}" | jq -e --arg k "$key" '[.keys[].key] | index($k)'
wallet KeyService RemoveKey "{\"account_id\":\"$ANA\",\"key\":\"$key\"}"
