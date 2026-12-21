# Try the local DICT and SPI mocks

Run `make setup` at the repository root. Use a fresh local seed, with no
other reader on the wallet stream. These examples use curl and the default
loopback ports, with mTLS off. The payment client also needs Python 3.9+
and uses only its standard library.

## Inspect a key

Run `sh examples/lookup.sh` to see the XML for the [seeded DICT key](../mock/dict/README.md#seed-data).
The account belongs to participant `99000002` and ends in `6789`. Add
`--closed` to see the second fixture. DICT can resolve both keys.
The account status matters when SPI processes the payment.

## Submit a payment and read its result

Run these from the repository root. The client calls curl for each request
and fills [the pacs.008 template](pacs008.xml) from the DICT response.
It makes a fresh lookup because the lookup and the payment share one
EndToEndId. The printed ID changes on every run.

```console
$ python3 examples/pay.py
DICT: 99000002 / 00456789
SPI: submitted <EndToEndId>
Result: ACSC

$ python3 examples/pay.py --closed
DICT: 99000002 / 00900001
SPI: submitted <EndToEndId>
Result: RJCT (AC07)
```

HTTP 201 means SPI stored the message. The client follows the
[stream](../mock/spi/README.md#endpoints) until a [pacs.002](../mock/spi/README.md#messages)
matches the submitted ID. The first payment settles. The second reaches
the [closed account](../mock/spi/README.md#seed-data) and is rejected.

The client reads at most 12 responses and deliberately leaves the stream
unacknowledged to avoid marking unrelated messages as read. Earlier results
can reappear. If the example times out, check the backlog and the printed ID
before submitting another payment. See the [integration guide](../docs/integration-guide.md#reading-what-the-spi-sends)
for long-running consumers.
