import json
import logging
from http.server import BaseHTTPRequestHandler

from .domain import Failed, KeyConflict, Processed, Request, StorageBusy, StorageError
from .service import transfer


def post(dsn, raw):
    try:
        data = json.loads(raw.decode("utf-8"))
    except (ValueError, RecursionError):
        return 400, {"error": "invalid_json"}
    try:
        req = Request.parse(data)
    except ValueError as exc:
        return 400, {"error": str(exc)}
    try:
        outcome = transfer(dsn, req)
    except StorageBusy:
        return 503, {"error": "database_busy"}
    except StorageError:
        logging.exception("Transfer persistence error")
        return 500, {"error": "internal_error"}
    match outcome:
        case Processed(transfer_id):
            return 201, {"transferId": transfer_id, "state": "PROCESSED"}
        case Failed(transfer_id, reason):
            status = 404 if reason == "wallet_not_found" else 422
            return status, {
                "transferId": transfer_id,
                "state": "FAILED",
                "error": reason,
            }
        case KeyConflict():
            return 409, {"error": "idempotency_conflict"}


class Handler(BaseHTTPRequestHandler):
    def reply(self, status, body):
        encoded = json.dumps(body).encode()
        logging.info("status=%s transfer_id=%s", status, body.get("transferId", "-"))
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(encoded)))
        if status == 503:
            self.send_header("Retry-After", "1")
        self.end_headers()
        self.wfile.write(encoded)

    def do_POST(self):
        if self.path != "/transfers":
            return self.reply(404, {"error": "route_not_found"})
        if self.headers.get_content_type() != "application/json":
            return self.reply(415, {"error": "expected_json"})
        try:
            size = int(self.headers.get("Content-Length", ""))
        except ValueError:
            return self.reply(400, {"error": "invalid_length"})
        if not 0 < size <= 8192:
            return self.reply(413 if size > 8192 else 400, {"error": "invalid_length"})
        self.reply(*post(self.server.dsn, self.rfile.read(size)))
