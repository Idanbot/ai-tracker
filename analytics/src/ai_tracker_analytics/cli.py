"""CLI and lightweight HTTP sidecar server for ai-tracker-analytics."""

from __future__ import annotations

import argparse
import json
import logging
import os
import sys
import threading
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any

from .pipeline import ENGINE_NAME, run_analytics_pipeline

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s [ai-tracker-analytics] %(levelname)s %(message)s",
)
log = logging.getLogger("ai_tracker_analytics")


class AnalyticsServiceState:
    def __init__(
        self,
        db_path: Path,
        tz_override: str | None,
        lookback_days: int,
        simulations: int,
        write_db: bool,
    ) -> None:
        self.db_path = db_path
        self.tz_override = tz_override
        self.lookback_days = lookback_days
        self.simulations = simulations
        self.write_db = write_db
        self._lock = threading.Lock()
        self.latest_payload: dict[str, Any] | None = None
        self.last_error: str | None = None

    def refresh(self) -> dict[str, Any]:
        with self._lock:
            if not self.db_path.exists():
                raise FileNotFoundError(f"SQLite DB not found yet: {self.db_path}")
            payload = run_analytics_pipeline(
                db_path=self.db_path,
                tz_override=self.tz_override,
                lookback_days=self.lookback_days,
                simulations=self.simulations,
                write_db=self.write_db,
            )
            self.latest_payload = payload
            self.last_error = None
            log.info(
                "Computed probabilistic analytics: %d events, %d snapshots, %d forecasts in %.1fms",
                payload["events_analyzed"],
                payload["snapshots_analyzed"],
                len(payload["forecasts"]),
                payload["compute_ms"],
            )
            return payload


def _make_handler(state: AnalyticsServiceState) -> type[BaseHTTPRequestHandler]:
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, fmt: str, *args: Any) -> None:
            log.info("%s - %s", self.address_string(), fmt % args)

        def _send_json(self, code: int, body: dict[str, Any]) -> None:
            raw = json.dumps(body, separators=(",", ":")).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def do_GET(self) -> None:  # noqa: N802
            if self.path == "/healthz":
                self._send_json(
                    HTTPStatus.OK,
                    {
                        "status": "ok",
                        "engine": ENGINE_NAME,
                        "db_exists": state.db_path.exists(),
                        "last_computed_at": (
                            state.latest_payload.get("computed_at")
                            if state.latest_payload
                            else None
                        ),
                        "last_error": state.last_error,
                    },
                )
                return
            if self.path == "/insights":
                if state.latest_payload is None:
                    try:
                        payload = state.refresh()
                    except Exception as exc:
                        state.last_error = str(exc)
                        self._send_json(
                            HTTPStatus.SERVICE_UNAVAILABLE, {"error": str(exc)}
                        )
                        return
                else:
                    payload = state.latest_payload
                self._send_json(HTTPStatus.OK, payload)
                return
            self._send_json(HTTPStatus.NOT_FOUND, {"error": "not found"})

        def do_POST(self) -> None:  # noqa: N802
            if self.path == "/refresh":
                try:
                    payload = state.refresh()
                    self._send_json(HTTPStatus.OK, payload)
                except Exception as exc:
                    state.last_error = str(exc)
                    log.exception("Refresh failed")
                    self._send_json(HTTPStatus.INTERNAL_SERVER_ERROR, {"error": str(exc)})
                return
            self._send_json(HTTPStatus.NOT_FOUND, {"error": "not found"})

    return Handler


def _parse_host_port(listen: str) -> tuple[str, int]:
    if ":" not in listen:
        return "0.0.0.0", int(listen)
    host, port_s = listen.rsplit(":", 1)
    return host or "0.0.0.0", int(port_s)


def _cmd_run(args: argparse.Namespace) -> int:
    payload = run_analytics_pipeline(
        db_path=args.db,
        tz_override=args.tz or None,
        lookback_days=args.lookback_days,
        simulations=args.simulations,
        immutable_ro=args.immutable,
        write_db=args.write_db,
    )
    if args.output:
        Path(args.output).write_text(json.dumps(payload, indent=2), encoding="utf-8")
    if args.stdout or (not args.write_db and not args.output):
        sys.stdout.write(json.dumps(payload, indent=2) + "\n")
    return 0


def _cmd_serve(args: argparse.Namespace) -> int:
    state = AnalyticsServiceState(
        db_path=Path(args.db),
        tz_override=args.tz or None,
        lookback_days=args.lookback_days,
        simulations=args.simulations,
        write_db=not args.no_write_db,
    )
    stop_event = threading.Event()
    interval_sec = max(60, int(args.interval_minutes * 60))

    def loop() -> None:
        # Wait briefly on startup if hub hasn't created DB yet
        for _ in range(30):
            if state.db_path.exists() or stop_event.is_set():
                break
            stop_event.wait(1.0)
        while not stop_event.is_set():
            try:
                state.refresh()
            except Exception as exc:
                state.last_error = str(exc)
                log.warning("Scheduled analytics run failed: %s", exc)
            stop_event.wait(interval_sec)

    worker = threading.Thread(target=loop, daemon=True, name="analytics-scheduler")
    worker.start()

    host, port = _parse_host_port(args.listen)
    server = ThreadingHTTPServer((host, port), _make_handler(state))
    log.info(
        "Serving ai-tracker-analytics (%s) on %s:%d (db=%s, interval=%dm)",
        ENGINE_NAME,
        host,
        port,
        args.db,
        args.interval_minutes,
    )
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        stop_event.set()
        server.server_close()
    return 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        prog="ai-tracker-analytics",
        description="Polars + NumPy probabilistic quota analytics & 7x24 burn profiler",
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_run = sub.add_parser("run", help="Run analytics once against a SQLite DB")
    p_run.add_argument("--db", required=True, help="Path to ai-tracker.db")
    p_run.add_argument("--tz", default=os.environ.get("TZ", ""), help="Timezone override")
    p_run.add_argument("--lookback-days", type=int, default=90)
    p_run.add_argument("--simulations", type=int, default=2000)
    p_run.add_argument(
        "--immutable",
        action="store_true",
        help="Open SQLite with immutable=1 (for read-only Docker volume mounts)",
    )
    p_run.add_argument(
        "--write-db",
        action="store_true",
        help="Upsert computed JSON bundle into derived_insights table",
    )
    p_run.add_argument("--stdout", action="store_true", help="Print JSON payload to stdout")
    p_run.add_argument("--output", default="", help="Optional output JSON file path")
    p_run.set_defaults(func=_cmd_run)

    p_srv = sub.add_parser("serve", help="Run periodic background worker + HTTP refresh sidecar")
    p_srv.add_argument("--db", default="/data/ai-tracker.db")
    p_srv.add_argument("--listen", default="0.0.0.0:8095")
    p_srv.add_argument("--interval-minutes", type=int, default=15)
    p_srv.add_argument("--tz", default=os.environ.get("TZ", ""))
    p_srv.add_argument("--lookback-days", type=int, default=90)
    p_srv.add_argument("--simulations", type=int, default=2000)
    p_srv.add_argument("--no-write-db", action="store_true")
    p_srv.set_defaults(func=_cmd_serve)

    args = parser.parse_args(argv)
    return int(args.func(args))


if __name__ == "__main__":
    raise SystemExit(main())
