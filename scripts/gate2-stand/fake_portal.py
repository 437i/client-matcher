#!/usr/bin/env python3
"""Fake loopback Bitrix24 портал для стенда 8.4.

Слушает только 127.0.0.1 и обслуживает только POST /crm.item.list.json по
контракту adapters/outbound/crm/bitrix24/verify.go: select/order/filter
(диапазон даты и OR-группа %title), пагинация start/next/total по 50 строк,
отказы семейств (403 ACCESS_DENIED, 429 QUERY_LIMIT_EXCEEDED + Retry-After),
а также карточки без поля даты и скрытые карточки. Наружу не печатает
фамилии, заголовки и ID карточек.
"""
import argparse
import datetime
import json
import os
import sys
import unicodedata
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

BIRTHDAY_FIELD = "ufCrm7_1656048422"
ENTITY_TYPE_ID = 135
PAGE_SIZE = 50
ALLOWED_PARAMS = {"entityTypeId", "select", "order", "filter", "start"}


class RequestError(ValueError):
    pass


class FilterError(RequestError):
    pass


def _norm_filter(value):
    return unicodedata.normalize("NFC", value or "").lower()


def _norm_name(value):
    text = unicodedata.normalize("NFC", value or "").lower().replace("ё", "е")
    return " ".join(text.split())


def _parse_day(value):
    if not isinstance(value, str):
        return None
    text = value.strip()
    if len(text) < 10 or text[4] != "-" or text[7] != "-":
        return None
    try:
        return datetime.date.fromisoformat(text[:10])
    except ValueError:
        return None


def _parse_filter_day(value):
    if not isinstance(value, str):
        raise FilterError("date bound must be a string")
    day = _parse_day(value)
    if day is None:
        raise FilterError("date bound must be YYYY-MM-DD")
    return day


def _title_contains(title, predicate):
    if title is None:
        return False
    return _norm_filter(predicate) in _norm_filter(title)


def _matches_or_group(group, card):
    if not isinstance(group, dict):
        raise FilterError("OR group must be an object")
    logic = group.get("logic")
    if logic != "OR":
        raise FilterError("OR group requires logic=OR")
    found = False
    matched = False
    for key, value in group.items():
        if key == "logic":
            continue
        if not isinstance(value, dict) or set(value.keys()) != {"%title"}:
            raise FilterError("unsupported OR condition")
        predicate = value["%title"]
        if not isinstance(predicate, str):
            raise FilterError("title predicate must be a string")
        found = True
        if _title_contains(card.get("title"), predicate):
            matched = True
    if not found:
        raise FilterError("empty OR group")
    return matched


def matches_filter(card, flt):
    if flt is None:
        return True
    if not isinstance(flt, dict) or not flt:
        raise FilterError("filter must be a non-empty object")

    start_day = None
    end_day = None
    or_groups = []
    for key, value in flt.items():
        if key == ">=" + BIRTHDAY_FIELD:
            start_day = _parse_filter_day(value)
        elif key == "<" + BIRTHDAY_FIELD:
            end_day = _parse_filter_day(value)
        elif isinstance(value, dict) and "logic" in value:
            if key != "0":
                raise FilterError("OR group must be placed at key 0")
            or_groups.append(value)
        else:
            raise FilterError("unsupported filter key")

    if start_day is not None or end_day is not None:
        card_day = _parse_day(card.get("birthday"))
        if card_day is None:
            return False
        if start_day is not None and card_day < start_day:
            return False
        if end_day is not None and card_day >= end_day:
            return False
    if or_groups:
        for group in or_groups:
            if not _matches_or_group(group, card):
                return False
    return True


def _extract_predicates(flt):
    if not isinstance(flt, dict):
        return []
    group = flt.get("0")
    if not isinstance(group, dict):
        return []
    predicates = []
    for key, value in group.items():
        if key == "logic":
            continue
        if isinstance(value, dict) and isinstance(value.get("%title"), str):
            predicates.append(value["%title"])
    return predicates


def _family_surname(family):
    title = ((family.get("site") or {}).get("title") or "").strip()
    if not title:
        return ""
    return _norm_name(title.split()[-1])


def _filter_day(flt):
    if not isinstance(flt, dict):
        return None
    raw = flt.get(">=" + BIRTHDAY_FIELD)
    if isinstance(raw, str):
        return raw.strip()
    return None


def find_request_fault(dataset, params):
    flt = params.get("filter") if isinstance(params, dict) else None
    request_day = _filter_day(flt)
    request_predicates = {_norm_name(item) for item in _extract_predicates(flt)}
    for family in dataset.get("families") or []:
        fault = family.get("fault")
        if not fault:
            continue
        site_day = ((family.get("site") or {}).get("birthday") or "").strip()
        surname = _family_surname(family)
        matched = False
        if request_day and site_day and request_day == site_day:
            matched = True
        if not matched and surname and surname in request_predicates:
            matched = True
        if matched:
            return fault
    return None


def _validate_params(params):
    if not isinstance(params, dict):
        raise RequestError("request body must be an object")
    unknown = set(params.keys()) - ALLOWED_PARAMS
    if unknown:
        raise RequestError("unsupported parameters")
    if params.get("entityTypeId") != ENTITY_TYPE_ID:
        raise RequestError("entityTypeId must be 135")
    select = params.get("select")
    if not isinstance(select, list) or not all(isinstance(item, str) for item in select):
        raise RequestError("select must be an array of strings")
    order = params.get("order")
    if order != {"id": "ASC"}:
        raise RequestError("order must be id ASC")
    start = params.get("start", 0)
    if isinstance(start, bool) or not isinstance(start, int) or start < 0:
        raise RequestError("start must be a non-negative integer")
    return select, start


def _render_item(card, select):
    item = {}
    for field in select:
        if field == "id":
            item["id"] = card.get("id")
        elif field == "title":
            item["title"] = card.get("title")
        elif field == BIRTHDAY_FIELD:
            if not card.get("omit_birthday"):
                item[BIRTHDAY_FIELD] = card.get("birthday")
    return item


def build_item_list_response(dataset, params):
    select, start = _validate_params(params)
    flt = params.get("filter")
    matched = []
    for card in dataset.get("cards") or []:
        if card.get("hidden"):
            continue
        if matches_filter(card, flt):
            matched.append(card)
    matched.sort(key=lambda card: int(card["id"]))
    total = len(matched)
    page = matched[start:start + PAGE_SIZE]
    body = {
        "result": {"items": [_render_item(card, select) for card in page]},
        "total": total,
    }
    next_offset = start + len(page)
    if next_offset < total:
        body["next"] = next_offset
    return body


def _error_body(code, description):
    return {"error": code, "error_description": description}


class PortalHandler(BaseHTTPRequestHandler):
    server_version = "Gate2StandFakePortal/1.0"

    def log_message(self, fmt, *args):
        return

    def _send_json(self, status, payload, headers=None):
        data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        for name, value in (headers or {}).items():
            self.send_header(name, value)
        self.end_headers()
        self.wfile.write(data)

    def _reject_method(self):
        path = self.path.split("?", 1)[0].rstrip("/")
        if path == "/crm.item.list.json":
            self._send_json(405, _error_body("ERROR_METHOD_NOT_ALLOWED", "only POST is allowed"))
        else:
            self._send_json(404, _error_body("ERROR_METHOD_NOT_FOUND", "method not found"))

    def do_GET(self):
        self._reject_method()

    def do_PUT(self):
        self._reject_method()

    def do_DELETE(self):
        self._reject_method()

    def do_HEAD(self):
        self._reject_method()

    def do_POST(self):
        path = self.path.split("?", 1)[0].rstrip("/")
        if path != "/crm.item.list.json":
            self._send_json(404, _error_body("ERROR_METHOD_NOT_FOUND", "method not found"))
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            length = 0
        raw = self.rfile.read(length) if length > 0 else b""
        try:
            params = json.loads(raw.decode("utf-8"))
        except Exception:
            self._send_json(400, _error_body("ERROR_INVALID_REQUEST", "invalid JSON body"))
            return
        try:
            fault = find_request_fault(self.server.portal_dataset, params)
            if fault:
                kind = fault.get("type")
                if kind == "access_denied":
                    self._send_json(
                        403,
                        _error_body("ACCESS_DENIED", "Access denied"),
                    )
                    return
                if kind == "rate_limit":
                    retry_after = fault.get("retry_after", 60)
                    self._send_json(
                        429,
                        _error_body("QUERY_LIMIT_EXCEEDED", "Too many requests"),
                        headers={"Retry-After": str(retry_after)},
                    )
                    return
                self._send_json(503, _error_body("OVERLOAD_LIMIT", "Synthetic fault"))
                return
            body = build_item_list_response(self.server.portal_dataset, params)
        except FilterError as exc:
            self._send_json(400, _error_body("ERROR_INVALID_FILTER", str(exc)))
            return
        except RequestError as exc:
            self._send_json(400, _error_body("ERROR_INVALID_REQUEST", str(exc)))
            return
        self._send_json(200, body)


class FakePortalServer(ThreadingHTTPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(self, address, dataset):
        self.portal_dataset = dataset
        super().__init__(address, PortalHandler)


def create_server(dataset, host="127.0.0.1", port=8081):
    if host != "127.0.0.1":
        raise ValueError("fake portal must bind only 127.0.0.1")
    return FakePortalServer((host, port), dataset)


def load_dataset(path):
    with open(path, encoding="utf-8") as handle:
        dataset = json.load(handle)
    if not isinstance(dataset, dict) or not isinstance(dataset.get("cards"), list):
        raise ValueError("dataset must contain cards array")
    return dataset


def main():
    parser = argparse.ArgumentParser(description="Fake Bitrix24 portal на 127.0.0.1 для стенда 8.4.")
    parser.add_argument("--corpus", required=True, help="JSON dataset, созданный corpus.py/run_controls.py")
    parser.add_argument("--host", default="127.0.0.1", help="только 127.0.0.1")
    parser.add_argument("--port", type=int, default=8081)
    args = parser.parse_args()
    if args.host != "127.0.0.1":
        print("host must be 127.0.0.1", file=sys.stderr)
        return 2
    if args.port < 0 or args.port > 65535:
        print("port must be 0..65535", file=sys.stderr)
        return 2
    try:
        dataset = load_dataset(args.corpus)
    except Exception as exc:
        print("cannot load corpus: %s" % type(exc).__name__, file=sys.stderr)
        return 2
    server = create_server(dataset, host=args.host, port=args.port)
    actual_port = server.server_address[1]
    print(
        "fake_portal listening on %s:%d cards=%d families=%d"
        % (args.host, actual_port, len(dataset.get("cards") or []), len(dataset.get("families") or [])),
        file=sys.stderr,
    )
    try:
        server.serve_forever(poll_interval=0.1)
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
