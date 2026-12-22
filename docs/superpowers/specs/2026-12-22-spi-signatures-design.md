# SPI message signatures (phase 32.7)

The rules are in the roadmap (32.7) and in [pki-profile.md](../../security/pki-profile.md); this records how the two
parts are built. Everything is behind `PKI_MODE=on` (mocks) and `WALLET_PKI_MODE=on` (wallet).

## Part 1: what participants send

- The wallet signs in one place, `SPIClient.Send`, with its `CERTPIA`. A message that cannot be signed is not sent and
  stays to be retried (`ErrUnavailable`).
- `mock/spi` verifies in one place, before the message is read (`Processor.Handle`), so every message type is covered.
  A failure is an `admi.002` (`Assinatura inválida`) citing the `PI-ResourceId`; the wallet already rejects the
  payment with that id and releases the reservation.
- The signer must be an active certificate of the sender in `mock/sta`, of purpose `CERTPIA`.
- The simulated banks sign too, with their own keys, when they originate a message (`spi.Service.Originate`).

## Part 2: what the SPI delivers

- `mock/spi` signs everything it delivers with the simulated Bacen's signing certificate (`spi.Service.Deliver`).
- The wallet verifies in one place, when it reads the stream, against its base of the Bacen's certificates.
- A message whose signature does not verify moves no money and is acknowledged, as an unreadable one is today; if the
  base of certificates could not be read, it is left to be delivered again.

## Left out

- A rejected return or status message of the wallet is only logged, as today.
