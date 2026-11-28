// Las operaciones de los fondos que comparten la terminal y la interfaz local: el estado
// mes a mes y el saldo de apertura. La regla es una sola: el cálculo vive en el almacén; aquí
// solo se pasa la llamada, y ninguna interfaz duplica reglas.

package app

import (
	"math/big"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/store"
)

// Funds lista los tres fondos: ABISOP, el campamento de retiros y la Única Sectorial.
func Funds() []store.Fund { return store.Funds }

// FundNamed devuelve el fondo con ese nombre (abisop, campamento o unica).
func FundNamed(name string) (store.Fund, error) {
	return store.FundNamed(name)
}

// SetFundOpening fija el saldo con que arranca un fondo mediante las reglas únicas del almacén.
func SetFundOpening(db *store.Store, fund, month string, balance accounting.Balance) error {
	return db.SetFundOpening(fund, month, balance)
}

// FundStatement arma el estado mes a mes del fondo mediante las reglas únicas del almacén.
func FundStatement(db *store.Store, fund, month string) ([]store.FundMonth, error) {
	return db.FundStatement(fund, month)
}

// UnicaPayout arma la lista de entrega de la Única Sectorial del año; con porcentaje nil, el 50 %.
func UnicaPayout(db *store.Store, year int, percent *big.Rat) (*store.Payout, error) {
	return db.UnicaPayout(year, percent)
}
