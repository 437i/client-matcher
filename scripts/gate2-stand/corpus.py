#!/usr/bin/env python3
"""Синтетический корпус стенда 8.4 для недостающих контролей Gate 2.

Корпус не содержит реальных данных. Эталонные счётчики считаются локально
по корпусу независимо от адаптера: нормализация NFC/нижний регистр/ё -> е,
фамилия ищется как подстрока нормализованного title, а для дефисной фамилии
допускается последовательность её частей среди кириллических фрагментов.
Синтетический портал сравнивает `%title` буквально (ё и е различны), поэтому
профиль стенда объявляет yo_equivalent=false: адаптер строит е/ё-варианты
предикатов, и ожидаемое predicates_count равно 2^(число «е» в фамилии).
Наружу печатаются только агрегаты и метки контролей.
"""
import argparse
import json
import os
import sys
import unicodedata
from datetime import date, timedelta

BIRTHDAY_FIELD = "ufCrm7_1656048422"
PAGE_SIZE = 50
NOISE_COUNT = 20


def normalize_name(value):
    text = unicodedata.normalize("NFC", value or "").lower().replace("ё", "е")
    return " ".join(text.split())


def normalize_filter(value):
    return unicodedata.normalize("NFC", value or "").lower()


def _is_cyrillic(ch):
    return "CYRILLIC" in unicodedata.name(ch, "")


def _cyrillic_runs(value):
    normalized = normalize_name(value)
    runs = []
    current = []
    for ch in normalized:
        if ch.isalpha() and _is_cyrillic(ch):
            current.append(ch)
        elif current:
            runs.append("".join(current))
            current = []
    if current:
        runs.append("".join(current))
    return runs


def _surname_matches_title(surname, title):
    title_norm = normalize_name(title)
    if not surname or not title_norm:
        return False
    if surname in title_norm:
        return True
    if "-" in surname:
        parts = surname.split("-")
        runs = _cyrillic_runs(title)
        if not parts or any(not part for part in parts):
            return False
        width = len(parts)
        for start in range(0, max(0, len(runs) - width + 1)):
            if runs[start:start + width] == parts:
                return True
    return False


def _birthday_kind(value):
    if value is None or value == "":
        return "missing", None
    if isinstance(value, str):
        text = value.strip()
        if len(text) >= 10 and text[4] == "-" and text[7] == "-":
            try:
                day = date.fromisoformat(text[:10]).isoformat()
                return "valid", day
            except ValueError:
                return "invalid", None
        return "invalid", None
    return "invalid", None


def _card(card_id, title, birthday, omit_birthday=False, hidden=False):
    return {
        "id": card_id,
        "title": title,
        "birthday": birthday,
        "omit_birthday": bool(omit_birthday),
        "hidden": bool(hidden),
    }


def _title_predicates_count(title):
    tokens = (title or "").split()
    if not tokens:
        return 0
    surname = normalize_name(tokens[-1])
    count = 1
    for ch in surname:
        if ch == "е":
            count *= 2
    return count


def _stage(coverage, reason, classification_reason, predicates_count,
           pages_read=0, records_examined=0, unique_records=0, duplicate_rows=0,
           eligible_count=0, competing_count=0, http_attempts=0, http_failures=0,
           branch_a_pages=0, branch_a_records=0, branch_b_pages=0, branch_b_records=0):
    return {
        "mode": "day_and_title",
        "coverage": coverage,
        "reason": reason,
        "classification_reason": classification_reason,
        "rule_version": 1,
        "predicate_version": 1,
        "predicates_count": predicates_count,
        "pages_read": pages_read,
        "records_examined": records_examined,
        "unique_records": unique_records,
        "duplicate_rows": duplicate_rows,
        "eligible_count": eligible_count,
        "competing_count": competing_count,
        "http_attempts": http_attempts,
        "http_failures": http_failures,
        "branch_a_pages": branch_a_pages,
        "branch_a_records": branch_a_records,
        "branch_b_pages": branch_b_pages,
        "branch_b_records": branch_b_records,
    }


def _expected(exit_code, overall_status, initial, final=None):
    if final is None:
        final = dict(initial)
    return {
        "exit_code": exit_code,
        "overall_status": overall_status,
        "plan_changed": False,
        "initial": initial,
        "final": final,
    }


def _build_families():
    families = []
    filler_counter = [0]

    def filler_day():
        day = date(1981, 1, 1) + timedelta(days=filler_counter[0])
        filler_counter[0] += 1
        return day.isoformat()

    def site_day(index):
        return (date(1990, 1, 1) + timedelta(days=index)).isoformat()

    def add(control, kind, site_title, day, cards, expected, fault=None, observation=None):
        for stage_name in ("initial", "final"):
            stage = expected[stage_name]
            if stage.get("predicates_count") == "auto":
                stage["predicates_count"] = _title_predicates_count(site_title)
        families.append({
            "control": control,
            "kind": kind,
            "site": {
                "id": 1001 + len(families),
                "title": site_title,
                "birthday": day,
            },
            "cards": cards,
            "fault": fault,
            "expected": expected,
            "observation": observation,
        })

    def base_id():
        return 100000 + len(families) * 1000

    # K4: кандидат без даты -> competing по совпадению строгого имени.
    base = base_id()
    add(
        "K4", "assert", "Иван Пропусков", site_day(0),
        [_card(base + 1, "Пропусков Иван", None)],
        _expected(0, "COMPLETE", _stage(
            "complete", "", "crm_birthday_missing", "auto",
            pages_read=2, records_examined=1, unique_records=1, duplicate_rows=0,
            eligible_count=0, competing_count=1, http_attempts=2,
            branch_a_pages=1, branch_b_pages=1, branch_b_records=1,
        )),
    )

    # K5: кандидат с некорректной датой -> competing.
    base = base_id()
    add(
        "K5", "assert", "Иван Некорректнов", site_day(1),
        [_card(base + 1, "Некорректнов Иван", "31.02.1990")],
        _expected(0, "COMPLETE", _stage(
            "complete", "", "crm_birthday_invalid", "auto",
            pages_read=2, records_examined=1, unique_records=1, duplicate_rows=0,
            eligible_count=0, competing_count=1, http_attempts=2,
            branch_a_pages=1, branch_b_pages=1, branch_b_records=1,
        )),
    )

    # K18: ровно 50 совпадений по фамилии; ветвь A находит 1 карточку дня.
    base = base_id()
    day = site_day(2)
    cards = [_card(base + 1, "Ровнов Иван", day)]
    for offset in range(2, 51):
        cards.append(_card(base + offset, "Ровнов Иван", filler_day()))
    add(
        "K18", "assert", "Иван Ровнов", day, cards,
        _expected(0, "COMPLETE", _stage(
            "complete", "", "", "auto",
            pages_read=2, records_examined=51, unique_records=50, duplicate_rows=1,
            eligible_count=1, competing_count=0, http_attempts=2,
            branch_a_pages=1, branch_a_records=1,
            branch_b_pages=1, branch_b_records=50,
        )),
    )

    # K19: ровно 51 совпадение -> вторая страница ветви B.
    base = base_id()
    day = site_day(3)
    cards = [_card(base + 1, "Переходов Иван", day)]
    for offset in range(2, 52):
        cards.append(_card(base + offset, "Переходов Иван", filler_day()))
    add(
        "K19", "assert", "Иван Переходов", day, cards,
        _expected(0, "COMPLETE", _stage(
            "complete", "", "", "auto",
            pages_read=3, records_examined=52, unique_records=51, duplicate_rows=1,
            eligible_count=1, competing_count=0, http_attempts=3,
            branch_a_pages=1, branch_a_records=1,
            branch_b_pages=2, branch_b_records=51,
        )),
    )

    # K20: конкурент без даты на последней странице ветви B.
    base = base_id()
    day = site_day(4)
    cards = [_card(base + 1, "Последов Иван", day)]
    for offset in range(2, 51):
        cards.append(_card(base + offset, "Последов Иван", filler_day()))
    cards.append(_card(base + 51, "Последов Иван", None))
    add(
        "K20", "assert", "Иван Последов", day, cards,
        _expected(0, "COMPLETE", _stage(
            "complete", "", "crm_birthday_missing", "auto",
            pages_read=3, records_examined=52, unique_records=51, duplicate_rows=1,
            eligible_count=1, competing_count=1, http_attempts=3,
            branch_a_pages=1, branch_a_records=1,
            branch_b_pages=2, branch_b_records=51,
        )),
    )

    # K11b: дефис с пробелами. Ветвь B с литеральным дефисом карточку не
    # находит, но ветвь A того же дня возвращает её; классификация даёт
    # competing, поэтому молчаливой потери нет.
    base = base_id()
    day = site_day(5)
    add(
        "K11b", "assert", "Иван Пробел-Дефисов", day,
        [_card(base + 1, "Пробел - Дефисов Иван", day)],
        _expected(0, "COMPLETE", _stage(
            "complete", "", "crm_multiple_people", "auto",
            pages_read=2, records_examined=1, unique_records=1, duplicate_rows=0,
            eligible_count=0, competing_count=1, http_attempts=2,
            branch_a_pages=1, branch_a_records=1,
            branch_b_pages=1, branch_b_records=0,
        )),
    )

    # K12: несколько людей в title -> competing, карточка не теряется.
    base = base_id()
    day = site_day(6)
    add(
        "K12", "assert", "Иван Многолюдов", day,
        [_card(base + 1, "Многолюдов Иван и Единов Анна", day)],
        _expected(0, "COMPLETE", _stage(
            "complete", "", "crm_multiple_people", "auto",
            pages_read=2, records_examined=2, unique_records=1, duplicate_rows=1,
            eligible_count=0, competing_count=1, http_attempts=2,
            branch_a_pages=1, branch_a_records=1,
            branch_b_pages=1, branch_b_records=1,
        )),
    )

    # K13a: латинская фамилия SITE -> preflight unknown без HTTP.
    base = base_id()
    add(
        "K13a", "assert", "Ivan Testov", site_day(7), [],
        _expected(1, "INCOMPLETE", _stage(
            "unknown", "site_name_unusable", "site_mixed_script", 0,
        )),
    )

    # K13b: латинский title CRM. Ветвь A находит карточку по дате, ветвь B
    # (кириллический предикат) — нет; итог not_eligible.
    base = base_id()
    day = site_day(8)
    add(
        "K13b", "assert", "Иван Латинов", day,
        [_card(base + 1, "Latinov Ivan", day)],
        _expected(0, "COMPLETE", _stage(
            "complete", "", "no_eligible_candidate", "auto",
            pages_read=2, records_examined=1, unique_records=1, duplicate_rows=0,
            eligible_count=0, competing_count=0, http_attempts=2,
            branch_a_pages=1, branch_a_records=1,
            branch_b_pages=1, branch_b_records=0,
        )),
    )

    # K25: поле даты отсутствует в ответе. Ошибка декодирования происходит
    # до инкремента страницы, поэтому pages_read=0, http_attempts=1.
    base = base_id()
    day = site_day(9)
    add(
        "K25", "assert", "Иван Скрытополев", day,
        [_card(base + 1, "Скрытополев Иван", day, omit_birthday=True)],
        _expected(1, "INCOMPLETE", _stage(
            "unknown", "field_not_visible", "no_eligible_candidate", "auto",
            http_attempts=1, http_failures=0,
        )),
    )

    # K26: 403 ACCESS_DENIED на первом запросе ветви A.
    base = base_id()
    day = site_day(10)
    add(
        "K26", "assert", "Иван Запретов", day,
        [_card(base + 1, "Запретов Иван", day)],
        _expected(1, "INCOMPLETE", _stage(
            "unknown", "access_denied", "no_eligible_candidate", "auto",
            http_attempts=1, http_failures=1,
        )),
        fault={"type": "access_denied"},
    )

    # K27: скрытая карточка-конкурент есть в эталоне, но не видна через портал.
    base = base_id()
    day = site_day(11)
    add(
        "K27", "observation", "Иван Теневиков", day,
        [
            _card(base + 1, "Теневиков Иван", day),
            _card(base + 2, "Теневиков Иван", None, hidden=True),
        ],
        _expected(0, "COMPLETE", _stage(
            "complete", "", "", "auto",
            pages_read=2, records_examined=2, unique_records=1, duplicate_rows=1,
            eligible_count=1, competing_count=0, http_attempts=2,
            branch_a_pages=1, branch_a_records=1,
            branch_b_pages=1, branch_b_records=1,
        )),
        observation={
            "delta_unique_vs_reference_surname": -1,
            "expected_visible_competing_count": 0,
        },
    )

    # K30: 429 с Retry-After. Initial расходует 1 HTTP и включает cooldown;
    # final в том же процессе получает quota без HTTP-вызовов.
    base = base_id()
    day = site_day(12)
    add(
        "K30", "assert", "Иван Лимитов", day,
        [_card(base + 1, "Лимитов Иван", day)],
        _expected(
            1, "INCOMPLETE",
            _stage(
                "incomplete", "quota", "no_eligible_candidate", "auto",
                http_attempts=1, http_failures=1,
            ),
            final=_stage(
                "incomplete", "quota", "", "auto",
                http_attempts=0, http_failures=0,
            ),
        ),
        fault={"type": "rate_limit", "retry_after": 120},
    )

    return families


def build_corpus():
    families = _build_families()
    noise_titles = [
        "Шумович Шум", "Фоновый Кадр", "Пустышкин Пример", "Заглушкин Тест",
        "Случайнов Образец", "Безликий Набор", "Пробников Шум", "Типовой Фон",
    ]
    noise = []
    for index in range(NOISE_COUNT):
        noise.append(_card(
            500000 + index,
            noise_titles[index % len(noise_titles)],
            (date(1975, 1, 1) + timedelta(days=index)).isoformat(),
        ))
    return {"families": families, "noise": noise}


def all_cards(corpus):
    cards = []
    for family in corpus["families"]:
        cards.extend(family["cards"])
    cards.extend(corpus.get("noise", []))
    return cards


def portal_dataset(corpus):
    return {
        "families": [
            {
                "control": family["control"],
                "site": {
                    "title": family["site"]["title"],
                    "birthday": family["site"]["birthday"],
                },
                "fault": family["fault"],
            }
            for family in corpus["families"]
        ],
        "cards": all_cards(corpus),
    }


def reference_counts(corpus, family):
    site = family["site"]
    surname = normalize_name(site["title"].split()[-1])
    cards = all_cards(corpus)
    counts = {
        "cards_total": len(cards),
        "family_cards": len(family["cards"]),
        "surname_matches": 0,
        "day_matches": 0,
        "other_day": 0,
        "missing_birthday": 0,
        "invalid_birthday": 0,
        "hidden_cards": 0,
    }
    for card in cards:
        if not _surname_matches_title(surname, card.get("title") or ""):
            continue
        counts["surname_matches"] += 1
        if card.get("hidden"):
            counts["hidden_cards"] += 1
        kind, day = _birthday_kind(card.get("birthday"))
        if kind == "missing":
            counts["missing_birthday"] += 1
        elif kind == "invalid":
            counts["invalid_birthday"] += 1
        elif day == site["birthday"]:
            counts["day_matches"] += 1
        else:
            counts["other_day"] += 1
    return counts


def write_private(path, data):
    flags = os.O_WRONLY | os.O_CREAT | os.O_TRUNC
    fd = os.open(path, flags, 0o600)
    try:
        os.chmod(path, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            fd = None
            if isinstance(data, str):
                handle.write(data)
            else:
                json.dump(data, handle, ensure_ascii=True, sort_keys=True)
    finally:
        if fd is not None:
            os.close(fd)


def main():
    parser = argparse.ArgumentParser(description="Синтетический корпус стенда 8.4 (агрегаты наружу).")
    parser.add_argument("--write", metavar="PATH", help="записать portal dataset JSON с правами 0600")
    parser.add_argument("--list-controls", action="store_true", help="напечатать метки контролей")
    args = parser.parse_args()

    corpus = build_corpus()
    if args.list_controls:
        print(" ".join(family["control"] for family in corpus["families"]))
    if args.write:
        dataset = portal_dataset(corpus)
        directory = os.path.dirname(os.path.abspath(args.write))
        if directory and not os.path.isdir(directory):
            os.makedirs(directory, mode=0o700, exist_ok=True)
        write_private(args.write, dataset)
        print("families=%d cards=%d" % (len(dataset["families"]), len(dataset["cards"])))
    if not args.list_controls and not args.write:
        print("families=%d cards=%d" % (len(corpus["families"]), len(all_cards(corpus))))
    return 0


if __name__ == "__main__":
    sys.exit(main())
