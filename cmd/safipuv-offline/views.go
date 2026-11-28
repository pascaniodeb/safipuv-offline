package main

import (
	"errors"
	"fmt"
	"io"
	"math/big"
	"strings"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/internal/export"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// money escribe un saldo en las tres monedas, omitiendo las que están en cero.
func money(balance accounting.Balance) string {
	var parts []string

	for _, item := range []struct {
		unit  string
		value *big.Rat
	}{{"Bs", balance.VES}, {"USD", balance.USD}, {"COP", balance.COP}} {
		if item.value.Sign() != 0 {
			parts = append(parts, engine.Format2(item.value)+" "+item.unit)
		}
	}

	if len(parts) == 0 {
		return "0"
	}

	return strings.Join(parts, "  ")
}

func printPostings(out io.Writer, db *store.Store, month string) error {
	if month == "" {
		return errors.New("falta -month\n" + usage)
	}

	postings, err := db.Postings(month)
	if err != nil {
		return err
	}

	if len(postings) == 0 {
		fmt.Fprintf(out, "El mes %s no tiene asientos registrados a mano.\n", month)

		return nil
	}

	fmt.Fprintf(out, "%-5s %-7s %-11s %-40s %-14s %s\n", "N°", "CUENTA", "FECHA", "CONCEPTO", "REFERENCIA", "MONTO")

	for _, posting := range postings {
		date := posting.Date
		if date == "" {
			date = "-"
		}

		fmt.Fprintf(out, "%-5d %-7s %-11s %-40s %-14s %s\n", posting.ID, posting.Code, date, posting.Concept, posting.Reference, money(posting.Amount))
	}

	return nil
}

func setFundOpening(out io.Writer, db *store.Store, fund, month, ves, usd, cop string) error {
	if fund == "" || month == "" {
		return errors.New("faltan -fund y -month\n" + usage)
	}

	balance, err := app.ParseCLIBalance(ves, usd, cop)
	if err != nil {
		return err
	}

	if err := app.SetFundOpening(db, fund, month, balance); err != nil {
		return err
	}

	fmt.Fprintf(out, "El fondo %s abre en %s con %s.\n", strings.ToLower(fund), month, money(balance))

	return nil
}

func printFund(out io.Writer, db *store.Store, name, month string) error {
	if name == "" || month == "" {
		return errors.New("faltan -fund y -month\n" + usage)
	}

	fund, err := app.FundNamed(name)
	if err != nil {
		return err
	}

	months, err := app.FundStatement(db, name, month)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Fondo %s hasta %s (cuentas %s y %s; en las monedas en que se recibió y se pagó).\n\n", fund.Label, month, fund.IncomeCode, fund.ExpenseCode)
	fmt.Fprintf(out, "%-8s %-34s %-34s %s\n", "MES", "ENTRÓ", "SALIÓ", "QUEDA")

	var negative []string

	for _, item := range months {
		mark := ""
		if hasNegative(item.Closing) {
			mark = "  (saldo negativo)"

			negative = append(negative, item.Month)
		}

		fmt.Fprintf(out, "%-8s %-34s %-34s %s%s\n", item.Month, money(item.Received), money(item.Sent), money(item.Closing), mark)
	}

	if len(negative) > 0 {
		fmt.Fprintf(out, "\nATENCIÓN: el saldo queda negativo en %s. Los fondos no se convierten entre monedas: puede ser que se pagó en una moneda lo que entró en otra.\n", strings.Join(negative, ", "))
	}

	last := months[len(months)-1]

	fmt.Fprintf(out, "\nSaldo anterior de %s: %s. Pendiente al cierre de %s: %s.\n", months[0].Month, money(months[0].Opening), last.Month, money(last.Closing))

	var wrote bool

	for _, item := range months {
		for _, movement := range item.Movements {
			if !wrote {
				fmt.Fprintf(out, "\n%-8s %-11s %-42s %-14s %s\n", "MES", "FECHA", "CONCEPTO", "REFERENCIA", "MONTO")

				wrote = true
			}

			date := movement.Date
			if date == "" {
				date = "-"
			}

			fmt.Fprintf(out, "%-8s %-11s %-42s %-14s %s\n", movement.Month, date, movement.Concept, movement.Reference, money(movement.Amount))
		}
	}

	return nil
}

// fit corta un texto al ancho de una columna.
func fit(text string, width int) string {
	runes := []rune(text)
	if len(runes) <= width {
		return text
	}

	return string(runes[:width-1]) + "…"
}

func printMatrix(out io.Writer, db *store.Store, offering string, year int, currency, outPath string) error {
	if offering == "" || year == 0 {
		return errors.New("faltan -offering y -year\n" + usage)
	}

	matrix, err := db.OfferingMatrix(engine.Key(strings.ToLower(strings.TrimSpace(offering))), year)
	if err != nil {
		return err
	}

	if len(matrix.Rows) == 0 {
		fmt.Fprintf(out, "Nadie entregó %s en %d.\n", matrix.Key.Label(), year)

		return nil
	}

	view, err := app.BuildMatrixView(matrix, currency)
	if err != nil {
		return err
	}

	shown, abbrevs := view.ShownMonths, view.Abbrevs

	if len(matrix.Names) > 1 {
		fmt.Fprintf(out, "ATENCIÓN: la casilla %s guardó colectas distintas este año (%s): los montos están sumados.\n\n", matrix.Key.Label(), strings.Join(matrix.Names, ", "))
	}

	fmt.Fprintf(out, "%s\n\n%-24s %-24s", view.Title, "IGLESIA", "PASTOR")

	for _, abbrev := range abbrevs {
		fmt.Fprintf(out, " %11s", abbrev)
	}

	fmt.Fprintf(out, " %12s\n", "TOTAL")

	cell := func(balance accounting.Balance, ok bool) string {
		if !ok || app.CurrencyBalance(balance, view.Currency).Sign() == 0 {
			return "-"
		}

		return engine.Format2(app.CurrencyBalance(balance, view.Currency))
	}

	for _, row := range matrix.Rows {
		fmt.Fprintf(out, "%-24s %-24s", fit(row.Church, 24), fit(row.Pastor, 24))

		for _, i := range shown {
			balance, ok := row.ByMonth[matrix.Months[i]]
			fmt.Fprintf(out, " %11s", cell(balance, ok))
		}

		fmt.Fprintf(out, " %12s\n", cell(row.Total, true))
	}

	fmt.Fprintf(out, "%-24s %-24s", "", "TOTALES")

	for _, i := range shown {
		balance, ok := matrix.Totals[matrix.Months[i]]
		fmt.Fprintf(out, " %11s", cell(balance, ok))
	}

	fmt.Fprintf(out, " %12s\n\nEn el año, en todas las monedas: %s.\n", cell(matrix.Total, true), money(matrix.Total))

	if outPath == "" {
		return nil
	}

	if err := export.Write(outPath, view.Table); err != nil {
		return err
	}

	fmt.Fprintf(out, "Tabla escrita en %s.\n", outPath)

	return nil
}

func printUnica(out io.Writer, db *store.Store, year int, percent, outPath string) error {
	if year == 0 {
		return errors.New("falta -year (el año en que se recogió la Única)\n" + usage)
	}

	var rate *big.Rat

	if strings.TrimSpace(percent) != "" {
		value, ok := new(big.Rat).SetString(strings.TrimSpace(percent))
		if !ok {
			return fmt.Errorf("-percent debe ser un número, por ejemplo 50: %q", percent)
		}

		rate = value
	}

	payout, err := app.UnicaPayout(db, year, rate)
	if err != nil {
		return err
	}

	if len(payout.Rows) == 0 {
		fmt.Fprintf(out, "Nadie entregó Única Sectorial en %d.\n", year)

		return nil
	}

	view := app.BuildUnicaView(payout)

	fmt.Fprintf(out, "%s\n\n%-24s %-24s %-30s %-30s %s\n", view.Title, "IGLESIA", "PASTOR", "ENTREGÓ EN EL AÑO", "SE LE ENTREGA", "FIRMA")

	for _, row := range payout.Rows {
		fmt.Fprintf(out, "%-24s %-24s %-30s %-30s %s\n", fit(row.Church, 24), fit(row.Pastor, 24), money(row.Total), money(row.Share), strings.Repeat("_", 14))
	}

	fmt.Fprintf(out, "%-24s %-24s %-30s %-30s\n", "", "TOTAL", money(payout.Total), money(payout.Share))

	if outPath == "" {
		return nil
	}

	if err := export.Write(outPath, view.Table); err != nil {
		return err
	}

	fmt.Fprintf(out, "\nLista escrita en %s.\n", outPath)

	return nil
}

func hasNegative(balance accounting.Balance) bool {
	return balance.VES.Sign() < 0 || balance.USD.Sign() < 0 || balance.COP.Sign() < 0
}
