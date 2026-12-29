#!/usr/bin/env python3
"""Эталонные счётчики по каждому псевдониму на основе полной выгрузки CRM.

Печатает только числа: сколько карточек содержит фамилию, сколько попадает
в календарный день записи SITE, объединение и разбивка по датам.
Нормализация повторяет семантику приложения: NFC, нижний регистр, ё -> е.
"""
import json
import sys
import unicodedata


def norm(value):
    return unicodedata.normalize("NFC", (value or "").lower()).replace("ё", "е")


def day_of(value):
    if not isinstance(value, str):
        return None
    text = value.strip()
    if len(text) >= 10 and text[4] == "-" and text[7] == "-":
        return text[5:10]
    return None


def main():
    if len(sys.argv) != 3:
        print("usage: reference_counts.py <cards.jsonl> <aliases.json>", file=sys.stderr)
        return 2
    cards_path, aliases_path = sys.argv[1], sys.argv[2]

    cards = []
    with open(cards_path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            card = json.loads(line)
            cards.append((norm(card.get("title")), day_of(card.get("birthday"))))

    with open(aliases_path, encoding="utf-8") as fh:
        aliases = json.load(fh)

    out = {}
    for alias, meta in aliases.items():
        surname = norm(meta["surname"])
        day = meta["day"][5:10]
        matches = [d for (title, d) in cards if surname and surname in title]
        out[alias] = {
            "surname_matches": len(matches),
            "day_matches": sum(1 for (_, d) in cards if d == day),
            "union": sum(1 for (title, d) in cards if (surname and surname in title) or d == day),
            "surname_no_valid_date": sum(1 for d in matches if d is None),
            "surname_other_day": sum(1 for d in matches if d is not None and d != day),
        }

    print(json.dumps(out, ensure_ascii=False, indent=1))
    return 0


if __name__ == "__main__":
    sys.exit(main())
