#!/usr/bin/env python3
"""Extrae del libro .xlsm del tesorero los datos de un mes y lo que Excel calculó con ellos.

Es la referencia de las pruebas de conformidad (engine/golden_test.go): el motor nuevo debe dar lo
mismo que la hoja REPORTE MENSUAL. El archivo que genera NO lleva nombres de pastores ni de iglesias
(solo identificadores R01, R02…) y no debe subirse al repositorio.

Uso: python3 tools/extract_golden.py LIBRO.xlsm golden/julio.json
"""
import json
import sys
import warnings

import openpyxl

warnings.filterwarnings("ignore")

# columna de la hoja → clave del motor
SHEET_COLUMNS = {"D": "diezmos", "E": "unica_sectorial", "F": "poder_uno", "G": "camp_retiros",
                 "H": "convencion", "I": "sede_nacional", "J": "abisop", "K": "temporal_1", "L": "temporal_2"}
# nombre en Historial_Meses → clave del motor (Evangelismo y Ofrenda Reg. la hoja no los suma)
HISTORY_NAMES = {"DIEZMOS": "diezmos", "UNICA SECTORIAL": "unica_sectorial", "PODER DEL UNO": "poder_uno",
                 "CAMPAMENTO DE RETIROS": "camp_retiros", "CONVENCION REG.": "convencion",
                 "MORIAH SEDE NAC.": "sede_nacional", "ABISOP": "abisop", "OFRENDA 1": "temporal_1",
                 "OFRENDA 2": "temporal_2"}
CURRENCIES = {"Bs.": "ves", "$": "usd", "PESOS": "cop"}
CONVENTION_LEVELS = {"CONVECCION NACIONAL": "nation", "CONVENCION REGIONAL": "region", "CONVENCION DISTRITAL": "district"}

# celdas de la hoja con el reparto: (nivel, concepto) → celda en bolívares
PARTS = {
    ("sector", "diezmos"): "C74", ("sector", "poder_uno"): "C75", ("sector", "unica_sectorial"): "C76",
    ("sector", "camp_retiros"): "C77", ("sector", "abisop"): "C78",
    ("district", "diezmos"): "H62", ("district", "poder_uno"): "H63",
    ("region", "diezmos"): "H67", ("region", "poder_uno"): "H68", ("region", "nucleo_estudio"): "H69",
    ("nation", "diezmos"): "H73", ("nation", "poder_uno"): "H74", ("nation", "sede_nacional"): "H75",
    ("nation", "convencion"): "H76", ("nation", "temporal_1"): "H77", ("nation", "temporal_2"): "H78",
}
LEVEL_TOTALS = {"sector": "C79", "district": "H65", "region": "H71", "nation": "H79"}


def number(value):
    """Texto decimal exacto de lo que Excel guardó; «-» o vacío es cero."""
    if value in (None, "", "-"):
        return "0"
    return repr(float(value))


def main(book, out):
    wb = openpyxl.load_workbook(book, data_only=True, keep_vba=True)
    sheet, history = wb["REPORTE MENSUAL"], wb["Historial_Meses"]
    month = str(sheet["I4"].value).strip().upper()

    rows = []
    for r in range(7, 57):
        pastor = sheet[f"C{r}"].value
        if pastor:
            rows.append({"id": f"R{len(rows) + 1:02d}", "sheet_row": r, "key": str(pastor)[:11].upper()})

    entries, ignored = [], {}
    for name, church, pastor, offering, currency, amount in (h[:6] for h in history.iter_rows(min_row=2, values_only=True)):
        if not name or str(name).strip().upper() != month:
            continue
        key = HISTORY_NAMES.get(str(offering).strip().upper())
        if key is None:
            ignored[str(offering)] = ignored.get(str(offering), 0) + 1
            continue
        for row in rows:  # igual que SUMIFS: el nombre del pastor contiene las 11 primeras letras de la fila
            if row["key"] in str(pastor).upper():
                entries.append({"row": row["id"], "offering": key, "currency": CURRENCIES[currency], "amount": number(amount)})

    expected = {
        "cells": {row["id"]: {key: number(sheet[f"{col}{row['sheet_row']}"].value) for col, key in SHEET_COLUMNS.items()} for row in rows},
        "totals": {key: number(sheet[f"{col}57"].value) for col, key in SHEET_COLUMNS.items()},
        "grand": number(sheet["C72"].value),
        "levels": {level: number(sheet[cell].value) for level, cell in LEVEL_TOTALS.items()},
        "parts": {f"{level}/{concept}": number(sheet[cell].value) for (level, concept), cell in PARTS.items()},
    }

    selector = str(sheet["A67"].value).strip().upper()
    data = {
        "month": month,
        "rates": {"usd": number(sheet["C58"].value), "cop": number(sheet["C59"].value)},
        "convention_level": CONVENTION_LEVELS.get(selector, ""),
        "temporaries": {"temporal_1": {"name": "OFRENDA 1", "level": "nation"}, "temporal_2": {"name": "OFRENDA 2", "level": "nation"}},
        "rows": [{"id": row["id"]} for row in rows],
        "entries": entries,
        "ignored": ignored,
        "expected": expected,
    }
    with open(out, "w", encoding="utf-8") as handle:
        json.dump(data, handle, ensure_ascii=False, indent=1)
    print(f"{month}: {len(rows)} pastores, {len(entries)} entradas, ignoradas {ignored} → {out}")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2])
