#!/usr/bin/env python3
"""Unit-тесты fake-портала стенда 8.4.

Проверяют только локальную семантику: фильтр %title (подстрока без учёта
регистра после NFC, буквальные ё и дефис), диапазон даты, OR-группу,
пагинацию 50/51 с next/total, отказы 403/429 и HTTP-контракт
POST /crm.item.list.json. Сеть ограничена loopback, внешние сервисы и БД не
используются.
"""
import json
import os
import tempfile
import threading
import unicodedata
import unittest
import urllib.error
import urllib.request

import fake_portal as portal

BIRTHDAY = portal.BIRTHDAY_FIELD


def make_card(card_id, title, birthday, omit_birthday=False, hidden=False):
    return {
        "id": card_id,
        "title": title,
        "birthday": birthday,
        "omit_birthday": bool(omit_birthday),
        "hidden": bool(hidden),
    }


def list_params(flt=None, start=None, select=None):
    params = {
        "entityTypeId": portal.ENTITY_TYPE_ID,
        "select": list(select) if select is not None else ["id", "title", BIRTHDAY],
        "order": {"id": "ASC"},
    }
    if flt is not None:
        params["filter"] = flt
    if start is not None:
        params["start"] = start
    return params


def date_filter(start_day, end_day):
    return {">=" + BIRTHDAY: start_day, "<" + BIRTHDAY: end_day}


def title_filter(*predicates):
    group = {"logic": "OR"}
    for index, predicate in enumerate(predicates):
        group[str(index)] = {"%title": predicate}
    return {"0": group}


def dataset(cards, families=None):
    return {"cards": cards, "families": families or []}


class FilterSemanticsTest(unittest.TestCase):
    def test_without_filter_all_cards_match(self):
        card = make_card(1, "Петров Иван", "1990-01-01")
        self.assertTrue(portal.matches_filter(card, None))

    def test_title_substring_case_insensitive_and_nfc(self):
        title = unicodedata.normalize("NFD", "Йван Петров")
        card = make_card(1, title, "1990-01-01")
        self.assertTrue(portal.matches_filter(card, title_filter("йВАН")))
        self.assertTrue(portal.matches_filter(card, title_filter("петров")))
        self.assertFalse(portal.matches_filter(card, title_filter("петрова")))

    def test_or_group_matches_any_predicate(self):
        card = make_card(1, "Петров Иван", "1990-01-01")
        self.assertTrue(portal.matches_filter(card, title_filter("сидоров", "петров")))
        self.assertFalse(portal.matches_filter(card, title_filter("сидоров", "иванов")))

    def test_yo_is_literal(self):
        with_yo = make_card(1, "Пётров Иван", "1990-01-01")
        with_e = make_card(2, "Петров Иван", "1990-01-01")
        self.assertFalse(portal.matches_filter(with_yo, title_filter("петров")))
        self.assertTrue(portal.matches_filter(with_yo, title_filter("пётров")))
        self.assertFalse(portal.matches_filter(with_e, title_filter("пётров")))

    def test_hyphen_is_literal(self):
        spaced = make_card(1, "Пробел - Дефисов Иван", "1990-01-01")
        joined = make_card(2, "Пробел-Дефисов Иван", "1990-01-01")
        self.assertFalse(portal.matches_filter(spaced, title_filter("пробел-дефисов")))
        self.assertTrue(portal.matches_filter(spaced, title_filter("дефисов")))
        self.assertTrue(portal.matches_filter(joined, title_filter("пробел-дефисов")))

    def test_date_range_includes_start_excludes_end(self):
        flt = date_filter("1990-01-02", "1990-01-03")
        self.assertTrue(portal.matches_filter(make_card(1, "А", "1990-01-02"), flt))
        self.assertTrue(portal.matches_filter(make_card(1, "А", "1990-01-02 00:00:00"), flt))
        self.assertFalse(portal.matches_filter(make_card(1, "А", "1990-01-03"), flt))
        self.assertFalse(portal.matches_filter(make_card(1, "А", "1990-01-01"), flt))
        self.assertFalse(portal.matches_filter(make_card(1, "А", None), flt))
        self.assertFalse(portal.matches_filter(make_card(1, "А", "31.02.1990"), flt))

    def test_date_and_title_require_both(self):
        flt = {
            ">=" + BIRTHDAY: "1990-01-02",
            "<" + BIRTHDAY: "1990-01-03",
        }
        flt.update(title_filter("петров"))
        self.assertTrue(portal.matches_filter(make_card(1, "Петров Иван", "1990-01-02"), flt))
        self.assertFalse(portal.matches_filter(make_card(1, "Петров Иван", "1990-01-04"), flt))
        self.assertFalse(portal.matches_filter(make_card(1, "Сидоров Иван", "1990-01-02"), flt))

    def test_invalid_filters_are_rejected(self):
        card = make_card(1, "Петров Иван", "1990-01-01")
        invalid = [
            {},
            [],
            {"id": 5},
            {">=" + BIRTHDAY: 19900101},
            {">=" + BIRTHDAY: "01.02.1990"},
            {"0": {"logic": "AND", "0": {"%title": "петров"}}},
            {"1": {"logic": "OR", "0": {"%title": "петров"}}},
            {"0": {"logic": "OR"}},
            {"0": {"logic": "OR", "0": {"title": "петров"}}},
            {"0": {"logic": "OR", "0": {"%title": 5}}},
        ]
        for flt in invalid:
            with self.subTest(filt=flt):
                with self.assertRaises(portal.FilterError):
                    portal.matches_filter(card, flt)


class PaginationTest(unittest.TestCase):
    def test_fifty_cards_have_no_next(self):
        cards = [make_card(i, "Петров Иван", "1990-01-01") for i in range(1, 51)]
        body = portal.build_item_list_response(dataset(cards), list_params())
        self.assertEqual(body["total"], 50)
        self.assertEqual(len(body["result"]["items"]), 50)
        self.assertNotIn("next", body)

    def test_fifty_one_cards_second_page(self):
        cards = [make_card(i, "Петров Иван", "1990-01-01") for i in range(1, 52)]
        data = dataset(cards)
        first = portal.build_item_list_response(data, list_params())
        self.assertEqual(first["total"], 51)
        self.assertEqual(len(first["result"]["items"]), 50)
        self.assertEqual(first["next"], 50)
        second = portal.build_item_list_response(data, list_params(start=50))
        self.assertEqual(second["total"], 51)
        self.assertEqual(len(second["result"]["items"]), 1)
        self.assertEqual(second["result"]["items"][0]["id"], 51)
        self.assertNotIn("next", second)

    def test_start_beyond_total_is_empty_page(self):
        cards = [make_card(i, "Петров Иван", "1990-01-01") for i in range(1, 52)]
        body = portal.build_item_list_response(dataset(cards), list_params(start=100))
        self.assertEqual(body["result"]["items"], [])
        self.assertEqual(body["total"], 51)
        self.assertNotIn("next", body)

    def test_empty_dataset(self):
        body = portal.build_item_list_response(dataset([]), list_params())
        self.assertEqual(body["result"]["items"], [])
        self.assertEqual(body["total"], 0)
        self.assertNotIn("next", body)

    def test_sorted_by_numeric_id(self):
        cards = [
            make_card(10, "А", "1990-01-01"),
            make_card(2, "Б", "1990-01-01"),
            make_card(1, "В", "1990-01-01"),
        ]
        body = portal.build_item_list_response(dataset(cards), list_params())
        ids = [item["id"] for item in body["result"]["items"]]
        self.assertEqual(ids, [1, 2, 10])

    def test_hidden_cards_excluded_from_total(self):
        cards = [
            make_card(1, "Петров Иван", "1990-01-01"),
            make_card(2, "Петров Иван", "1990-01-01", hidden=True),
        ]
        body = portal.build_item_list_response(dataset(cards), list_params())
        self.assertEqual(body["total"], 1)
        self.assertEqual([item["id"] for item in body["result"]["items"]], [1])

    def test_select_and_omitted_birthday(self):
        cards = [
            make_card(1, "Петров Иван", "1990-01-01", omit_birthday=True),
            make_card(2, "Сидоров Иван", None),
        ]
        data = dataset(cards)
        short = portal.build_item_list_response(data, list_params(select=["id", "title"]))
        self.assertEqual(short["result"]["items"][0], {"id": 1, "title": "Петров Иван"})
        full = portal.build_item_list_response(data, list_params())
        self.assertEqual(full["result"]["items"][0], {"id": 1, "title": "Петров Иван"})
        self.assertIn(BIRTHDAY, full["result"]["items"][1])
        self.assertIsNone(full["result"]["items"][1][BIRTHDAY])

    def test_parameter_validation(self):
        data = dataset([])
        invalid = [
            None,
            [],
            {"entityTypeId": 136, "select": ["id"], "order": {"id": "ASC"}},
            {"entityTypeId": 135, "select": ["id"], "order": {"id": "DESC"}},
            {"entityTypeId": 135, "select": ["id"], "order": {"id": "ASC"}, "extra": 1},
            {"entityTypeId": 135, "select": "id", "order": {"id": "ASC"}},
            {"entityTypeId": 135, "select": [1], "order": {"id": "ASC"}},
            {"entityTypeId": 135, "select": ["id"], "order": {"id": "ASC"}, "start": -1},
            {"entityTypeId": 135, "select": ["id"], "order": {"id": "ASC"}, "start": True},
            {"entityTypeId": 135, "select": ["id"], "order": {"id": "ASC"}, "start": "0"},
        ]
        for params in invalid:
            with self.subTest(params=params):
                with self.assertRaises(portal.RequestError):
                    portal.build_item_list_response(data, params)


class FaultMatchingTest(unittest.TestCase):
    def setUp(self):
        self.data = dataset(
            [],
            [
                {
                    "site": {"title": "Иван Запретов", "birthday": "1990-02-01"},
                    "fault": {"type": "access_denied"},
                },
                {
                    "site": {"title": "Иван Лимитов", "birthday": "1990-02-02"},
                    "fault": {"type": "rate_limit", "retry_after": 120},
                },
            ],
        )

    def test_fault_by_date(self):
        first = portal.find_request_fault(
            self.data, list_params(date_filter("1990-02-01", "1990-02-02"))
        )
        self.assertEqual(first, {"type": "access_denied"})
        second = portal.find_request_fault(
            self.data, list_params(date_filter("1990-02-02", "1990-02-03"))
        )
        self.assertEqual(second, {"type": "rate_limit", "retry_after": 120})

    def test_fault_by_title_predicate(self):
        first = portal.find_request_fault(self.data, list_params(title_filter("запретов")))
        self.assertEqual(first, {"type": "access_denied"})
        second = portal.find_request_fault(self.data, list_params(title_filter("лимитов")))
        self.assertEqual(second, {"type": "rate_limit", "retry_after": 120})

    def test_no_fault_for_other_requests(self):
        self.assertIsNone(portal.find_request_fault(self.data, list_params()))
        self.assertIsNone(portal.find_request_fault(self.data, list_params(flt={})))
        self.assertIsNone(
            portal.find_request_fault(
                self.data, list_params(date_filter("1990-02-05", "1990-02-06"))
            )
        )
        self.assertIsNone(
            portal.find_request_fault(self.data, list_params(title_filter("петров")))
        )


class HTTPContractTest(unittest.TestCase):
    def setUp(self):
        self.families = [
            {
                "site": {"title": "Иван Запретов", "birthday": "1990-02-01"},
                "fault": {"type": "access_denied"},
            },
            {
                "site": {"title": "Иван Лимитов", "birthday": "1990-02-02"},
                "fault": {"type": "rate_limit", "retry_after": 120},
            },
        ]
        self.cards = [make_card(i, "Петров Иван", "1990-03-01") for i in range(1, 52)]
        self.server = portal.create_server(
            dataset(self.cards, self.families), host="127.0.0.1", port=0
        )
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)

    def _request(self, method, path, payload=None):
        data = None
        headers = {}
        if payload is not None:
            raw = payload if isinstance(payload, bytes) else json.dumps(payload).encode("utf-8")
            data = raw
            headers["Content-Type"] = "application/json"
        request = urllib.request.Request(
            "http://127.0.0.1:%d%s" % (self.port, path),
            data=data,
            headers=headers,
            method=method,
        )
        try:
            with urllib.request.urlopen(request, timeout=5) as response:
                body = response.read().decode("utf-8")
                return response.status, dict(response.headers), json.loads(body)
        except urllib.error.HTTPError as exc:
            body = exc.read().decode("utf-8")
            headers_dict = dict(exc.headers or {})
            return exc.code, headers_dict, json.loads(body)

    def test_post_paginates(self):
        status, _, body = self._request("POST", "/crm.item.list.json", list_params())
        self.assertEqual(status, 200)
        self.assertEqual(body["total"], 51)
        self.assertEqual(len(body["result"]["items"]), 50)
        self.assertEqual(body["next"], 50)
        status, _, second = self._request(
            "POST", "/crm.item.list.json", list_params(start=50)
        )
        self.assertEqual(status, 200)
        self.assertEqual(len(second["result"]["items"]), 1)
        self.assertNotIn("next", second)

    def test_wrong_method_and_path(self):
        status, _, body = self._request("GET", "/crm.item.list.json")
        self.assertEqual(status, 405)
        self.assertEqual(body["error"], "ERROR_METHOD_NOT_ALLOWED")
        status, _, body = self._request("POST", "/crm.item.get.json", list_params())
        self.assertEqual(status, 404)
        self.assertEqual(body["error"], "ERROR_METHOD_NOT_FOUND")

    def test_invalid_json_and_filter(self):
        status, _, body = self._request("POST", "/crm.item.list.json", b"{")
        self.assertEqual(status, 400)
        self.assertEqual(body["error"], "ERROR_INVALID_REQUEST")
        params = list_params()
        params["filter"] = {"id": 1}
        status, _, body = self._request("POST", "/crm.item.list.json", params)
        self.assertEqual(status, 400)
        self.assertEqual(body["error"], "ERROR_INVALID_FILTER")

    def test_access_denied_fault(self):
        status, _, body = self._request(
            "POST",
            "/crm.item.list.json",
            list_params(date_filter("1990-02-01", "1990-02-02")),
        )
        self.assertEqual(status, 403)
        self.assertEqual(body["error"], "ACCESS_DENIED")

    def test_rate_limit_fault_with_retry_after(self):
        status, headers, body = self._request(
            "POST",
            "/crm.item.list.json",
            list_params(date_filter("1990-02-02", "1990-02-03")),
        )
        self.assertEqual(status, 429)
        self.assertEqual(headers.get("Retry-After"), "120")
        self.assertEqual(body["error"], "QUERY_LIMIT_EXCEEDED")

    def test_binds_only_loopback(self):
        with self.assertRaises(ValueError):
            portal.create_server(dataset([]), host="0.0.0.0", port=0)


class DatasetLoadingTest(unittest.TestCase):
    def test_load_dataset_validates_shape(self):
        with tempfile.TemporaryDirectory() as tmp:
            good = os.path.join(tmp, "good.json")
            with open(good, "w", encoding="utf-8") as handle:
                json.dump(dataset([]), handle)
            self.assertEqual(portal.load_dataset(good)["cards"], [])

            bad = os.path.join(tmp, "bad.json")
            with open(bad, "w", encoding="utf-8") as handle:
                json.dump({"families": []}, handle)
            with self.assertRaises(ValueError):
                portal.load_dataset(bad)


if __name__ == "__main__":
    unittest.main()
