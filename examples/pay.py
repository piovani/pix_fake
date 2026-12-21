"""Send one synthetic payment to the local mocks. Requires Python 3.9+ and curl."""
import argparse
from datetime import datetime, timezone
from pathlib import Path
import secrets
import subprocess
from tempfile import TemporaryDirectory
from xml.etree import ElementTree as ET

DICT = "http://127.0.0.1:8080/api/v2"
SPI = "http://127.0.0.1:8081"


def curl(url, *options, data=None):
    return subprocess.run(
        ["curl", "--silent", "--show-error", "--fail", "--max-time", "10",
         "--noproxy", "*", *options, url],
        input=data, stdout=subprocess.PIPE, check=True,
    ).stdout


def lookup(key, e2e):
    response = curl(
        f"{DICT}/entries/{key}",
        "-H", "X-Participant-ISPB: 99000001",
        "-H", "PI-RequestingParticipant: 99000001",
        "-H", "PI-PayerId: 52998224725",
        "-H", f"PI-EndToEndId: {e2e}",
    )
    return ET.fromstring(response).find(".//{*}Entry/{*}Account")


def result(e2e):
    stream = "/api/v1/out/99000001/stream/"
    path = stream + "start"
    with TemporaryDirectory() as tmp:
        headers = Path(tmp) / "headers"
        for _ in range(12):
            body = curl(SPI + path, "--dump-header", str(headers))
            path = next(line.split(":", 1)[1].strip() for line in headers.read_text().splitlines()
                        if line.lower().startswith("pi-pull-next:"))
            if not path.startswith(stream):
                raise ValueError("Unexpected stream path")
            if not body:
                continue
            for tx in ET.fromstring(body).iterfind(".//{*}TxInfAndSts"):
                if tx.findtext("{*}OrgnlEndToEndId") == e2e:
                    status = tx.findtext("{*}TxSts")
                    reason = tx.findtext("{*}StsRsnInf/{*}Rsn/{*}Cd")
                    return status, reason
    raise TimeoutError(f"No result yet for {e2e}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--closed", action="store_true", help="Use the closed account fixture")
    args = parser.parse_args()
    key = "24681357928" if args.closed else "39053344705"
    now = datetime.now(timezone.utc)
    e2e = f"E99000001{now:%Y%m%d%H%M}{secrets.token_hex(6)[:11]}"
    account = lookup(key, e2e)
    participant = account.findtext("{*}Participant")
    number = account.findtext("{*}AccountNumber")
    print(f"DICT: {participant} / {number}")
    # Both seeded keys are CPF keys for checking accounts, so the key is the owner ID.
    template = Path(__file__).with_name("pacs008.xml").read_text(encoding="utf-8")
    payment = template.format(
        key=key, e2e=e2e, participant=participant, number=number,
        branch=account.findtext("{*}Branch"), message="M99000001" + secrets.token_hex(12)[:23],
        now=now.isoformat(timespec="milliseconds").replace("+00:00", "Z"),
    )
    curl(SPI + "/api/v1/in/99000001/msgs",
         "-H", "Content-Type: application/xml; charset=utf-8",
         "--data-binary", "@-", data=payment.encode())
    print(f"SPI: submitted {e2e}")
    status, reason = result(e2e)
    print(f"Result: {status}" + (f" ({reason})" if reason else ""))
    if (status, reason) != (("RJCT", "AC07") if args.closed else ("ACSC", None)):
        raise SystemExit("Unexpected result. Check the mock seed and fault settings.")


if __name__ == "__main__":
    main()
