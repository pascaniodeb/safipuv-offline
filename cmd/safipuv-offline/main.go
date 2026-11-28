// safipuv-offline: el puesto de trabajo del tesorero sin internet. El tesorero usa la interfaz
// local (serve); la terminal queda para quien construye y prueba el programa.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/pascaniodeb/safipuv-offline/accounting"
	"github.com/pascaniodeb/safipuv-offline/contabilidad"
	"github.com/pascaniodeb/safipuv-offline/engine"
	"github.com/pascaniodeb/safipuv-offline/internal/app"
	"github.com/pascaniodeb/safipuv-offline/internal/platform"
	"github.com/pascaniodeb/safipuv-offline/internal/update"
	"github.com/pascaniodeb/safipuv-offline/internal/web"
	"github.com/pascaniodeb/safipuv-offline/legacy"
	"github.com/pascaniodeb/safipuv-offline/store"
)

const usage = `uso:
  safipuv-offline import-book -book LIBRO.xlsm -db DATOS.sqlite [-year 2026] [-conventions "2026-06=region"]
  safipuv-offline import-plantilla -file plantilla-importacion-reportes.xlsx -db DATOS.sqlite
                  [-month AAAA-MM] [-usd TASA] [-cop TASA] [-convention nation|region|district] [-levels "1=sector,2=region"]
  safipuv-offline set-month   -db DATOS.sqlite -month AAAA-MM -convention district|region|nation
  safipuv-offline declare-emergency -db DATOS.sqlite -from AAAA-MM -to AAAA-MM -percent 50 -on sector,district,region -reason "MOTIVO"
  safipuv-offline revoke-emergency  -db DATOS.sqlite -id N -reason "MOTIVO"
  safipuv-offline emergencies -db DATOS.sqlite
  safipuv-offline chain       -db DATOS.sqlite
  safipuv-offline set-opening -db DATOS.sqlite -month AAAA-MM [-ves 0] [-usd 0] [-cop 0]
  safipuv-offline post        -db DATOS.sqlite -month AAAA-MM -code E-121 [-date AAAA-MM-DD] [-concept TEXTO] [-ref REFERENCIA] [-ves 0] [-usd 0] [-cop 0]
  safipuv-offline postings    -db DATOS.sqlite -month AAAA-MM
  safipuv-offline set-fund-opening -db DATOS.sqlite -fund abisop|campamento|unica -month AAAA-MM [-ves 0] [-usd 0] [-cop 0]
  safipuv-offline fund        -db DATOS.sqlite -fund abisop|campamento|unica -month AAAA-MM
  safipuv-offline matrix      -db DATOS.sqlite -offering diezmos -year 2026 [-currency ves|usd|cop] [-out TABLA.xlsx]
  safipuv-offline unica       -db DATOS.sqlite -year 2025 [-percent 50] [-out LISTA.xlsx]
  safipuv-offline unpost      -db DATOS.sqlite -id N
  safipuv-offline suggest     -db DATOS.sqlite -month AAAA-MM [-currency ves|usd|cop] [-post]
  safipuv-offline statement   -db DATOS.sqlite -month AAAA-MM
  safipuv-offline export-accounting -db DATOS.sqlite -month AAAA-MM -template contabilidad-sectorial.xlsx -out SALIDA.xlsx [-sector NOMBRE]
  safipuv-offline months      -db DATOS.sqlite
  safipuv-offline report      -db DATOS.sqlite -month AAAA-MM
  safipuv-offline serve       -db DATOS.sqlite [-port N] [-no-browser]`

// version es la versión que se muestra en el pie de la interfaz; la fija la compilación.
var version = "dev"

func main() {
	if err := run(normalizeArgs(os.Args[1:]), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		reportFatal(err)
		os.Exit(1)
	}
}

// normalizeArgs convierte el doble clic (el ejecutable lanzado sin argumentos) en `serve`: es lo que
// espera el tesorero, que nunca escribe comandos.
func normalizeArgs(args []string) []string {
	if len(args) == 0 {
		return []string{"serve"}
	}

	return args
}

// reportFatal deja constancia de un error que llegó a main. En Windows el ejecutable no tiene consola
// (-H=windowsgui): sin esto el error se perdería en silencio, así que va al registro y a un cuadro de mensaje.
func reportFatal(err error) {
	if runtime.GOOS != "windows" {
		return
	}

	if _, logErr := platform.OpenLog(); logErr == nil {
		platform.Logf("error fatal: %v", err)
	}

	platform.ShowMessageBox("SAFIPUV no pudo abrirse", err.Error())
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}

	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	book := flags.String("book", "", "libro .xlsm del tesorero")
	dbPath := flags.String("db", "", "archivo de datos SQLite")
	month := flags.String("month", "", "mes AAAA-MM")
	year := flags.Int("year", 0, "año (del libro, si no lo trae; o el de la consulta)")
	file := flags.String("file", "", "plantilla de importación de reportes")
	usd := flags.String("usd", "", "bolívares por dólar (si no, la de la plantilla)")
	cop := flags.String("cop", "", "pesos por bolívar (si no, la de la plantilla)")
	convention := flags.String("convention", "nation", "nivel de la convención: district, region o nation")
	levels := flags.String("levels", "", "nivel de cada colecta temporal, por casilla: 1=sector,2=region")
	names := flags.String("names", "", "descripción de cada colecta temporal, por casilla y separadas por punto y coma: \"1=Ofrenda regional;2=Evangelismo\"")
	conventions := flags.String("conventions", "", "nivel de la convención por mes: 2026-06=region,2026-07=nation")
	from := flags.String("from", "", "primer mes de la emergencia")
	to := flags.String("to", "", "último mes de la emergencia")
	percent := flags.String("percent", "", "porcentaje, por ejemplo 50 (de la emergencia o de la entrega de la Única)")
	on := flags.String("on", "", "niveles que alcanza la emergencia: sector,district,region")
	reason := flags.String("reason", "", "motivo (entre 10 y 255 caracteres)")
	id := flags.Int64("id", 0, "número de la emergencia o del asiento")
	code := flags.String("code", "", "cuenta del plan de cuentas, por ejemplo E-121")
	ref := flags.String("ref", "", "referencia del asiento (número de comprobante o de transferencia)")
	date := flags.String("date", "", "fecha del asiento, AAAA-MM-DD, dentro de su mes")
	concept := flags.String("concept", "", "concepto del asiento")
	fund := flags.String("fund", "", "fondo: abisop, campamento o unica")
	offering := flags.String("offering", "", "ofrenda: diezmos, poder_uno, sede_nacional, convencion, unica_sectorial, camp_retiros, abisop o temporal_1…")
	ves := flags.String("ves", "", "monto en bolívares")
	template := flags.String("template", "", "hoja oficial contabilidad-sectorial.xlsx")
	outPath := flags.String("out", "", "archivo de salida")
	sector := flags.String("sector", "", "nombre del sector para la hoja")
	currency := flags.String("currency", "ves", "moneda en que se envía lo sugerido: ves, usd o cop")
	doPost := flags.Bool("post", false, "asienta lo sugerido en la contabilidad del mes")
	port := flags.Int("port", 0, "puerto del servidor local (0: uno libre al azar)")
	noBrowser := flags.Bool("no-browser", false, "no abrir el navegador al arrancar")

	if err := flags.Parse(args[1:]); err != nil {
		return err
	}

	// Para `serve` sin -db, la base vive en la carpeta de datos de SAFIPUV
	// (%LOCALAPPDATA%\SAFIPUV en Windows, ~/.local/share/safipuv en otros SO), creada por
	// DataDir() en el primer arranque. Nunca junto al .exe ni en el repositorio.
	if args[0] == "serve" && *dbPath == "" {
		defaultDb, err := platform.DbPath()
		if err != nil {
			return err
		}
		*dbPath = defaultDb
	}

	if *dbPath == "" {
		return errors.New("falta -db\n" + usage)
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}

	defer func() { _ = db.Close() }()

	switch args[0] {
	case "import-book":
		return importBook(out, db, *book, *year, *conventions)
	case "import-plantilla":
		if *file == "" {
			return errors.New("falta -file\n" + usage)
		}

		return importPlantilla(out, db, app.PlantillaOptions{File: *file, Month: *month, USD: *usd, COP: *cop, Convention: *convention, Levels: *levels, Names: parseNames(*names)})
	case "serve":
		return serve(out, db, filepath.Dir(*dbPath), *port, *noBrowser)
	case "set-month":
		return setMonth(out, db, *month, *convention)
	case "declare-emergency":
		return declareEmergency(out, db, *from, *to, *percent, *on, *reason)
	case "revoke-emergency":
		return revokeEmergency(out, db, *id, *reason)
	case "emergencies":
		return listEmergencies(out, db)
	case "set-opening":
		return setOpening(out, db, *month, *ves, *usd, *cop)
	case "post":
		return post(out, db, store.Posting{Month: *month, Date: *date, Code: *code, Concept: *concept, Reference: *ref}, *ves, *usd, *cop)
	case "postings":
		return printPostings(out, db, *month)
	case "set-fund-opening":
		return setFundOpening(out, db, *fund, *month, *ves, *usd, *cop)
	case "fund":
		return printFund(out, db, *fund, *month)
	case "matrix":
		return printMatrix(out, db, *offering, *year, *currency, *outPath)
	case "unica":
		return printUnica(out, db, *year, *percent, *outPath)
	case "unpost":
		return unpost(out, db, *id)
	case "suggest":
		return suggest(out, db, *month, *currency, *doPost)
	case "statement":
		return printStatement(out, db, *month)
	case "export-accounting":
		return exportAccounting(out, db, *month, *template, *outPath, *sector)
	case "chain":
		return printChain(out, db)
	case "months":
		return listMonths(out, db)
	case "report":
		return printReport(out, db, *month)
	default:
		return errors.New("comando desconocido: " + args[0] + "\n" + usage)
	}
}

func importBook(out io.Writer, db *store.Store, path string, year int, conventions string) error {
	if path == "" {
		return errors.New("falta -book\n" + usage)
	}

	book, err := legacy.Read(path, year)
	if err != nil {
		return err
	}

	levels := map[string]engine.Level{}

	for _, pair := range strings.Split(conventions, ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}

		month, level, ok := strings.Cut(pair, "=")
		if !ok {
			return fmt.Errorf("-conventions debe ser como 2026-06=region: %q", pair)
		}

		levels[strings.TrimSpace(month)] = engine.Level(strings.TrimSpace(level))
	}

	if err := book.ApplyConventions(levels); err != nil {
		return err
	}

	if err := db.ImportBook(book); err != nil {
		return err
	}

	fmt.Fprintf(out, "Libro importado: %d meses, %d líneas de ofrendas, %d líneas de contabilidad.\n", len(book.Months), len(book.Entries), len(book.Ledger))

	for _, issue := range book.Issues {
		where := issue.Sheet
		if issue.Row > 0 {
			where = fmt.Sprintf("%s, fila %d", issue.Sheet, issue.Row)
		}

		fmt.Fprintf(out, "  [%s] %s: %s\n", issue.Severity, where, issue.Message)
	}

	return nil
}

func listMonths(out io.Writer, db *store.Store) error {
	months, err := db.Months()
	if err != nil {
		return err
	}

	for _, month := range months {
		rate := "con tasa"
		if !month.HasRate {
			rate = "SIN TASA"
		}

		fmt.Fprintf(out, "%s  %5d líneas  %s\n", month.Month, month.Entries, rate)
	}

	return nil
}

func printReport(out io.Writer, db *store.Store, month string) error {
	if month == "" {
		return errors.New("falta -month\n" + usage)
	}

	view, err := app.Report(db, month)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Reporte de %s (%d pastores). Todo en bolívares; dólares y pesos con las tasas del mes.\n\n", view.Month, view.Pastors)
	fmt.Fprintf(out, "%-26s %16s %14s %18s\n", "OFRENDA", "BOLÍVARES", "DÓLARES", "PESOS")

	for _, row := range view.Offerings {
		fmt.Fprintf(out, "%-26s %16s %14s %18s\n", row.Label, engine.Format2(row.VES), app.Amount2(row.USD), app.Amount2(row.COP))
	}

	fmt.Fprintf(out, "%-26s %16s %14s %18s\n\n", "TOTAL", engine.Format2(view.Total.VES), app.Amount2(view.Total.USD), app.Amount2(view.Total.COP))
	fmt.Fprintf(out, "%-26s %16s\n", "REPARTO", "BOLÍVARES")

	for _, line := range view.Levels {
		fmt.Fprintf(out, "%-26s %16s\n", line.Label, engine.Format2(line.Amount))
	}

	if view.Emergency == nil {
		return nil
	}

	emergency := view.Emergency

	fmt.Fprintf(out, "\nEMERGENCIA ECONÓMICA (%s %% de los diezmos, de %s a %s)\n", emergency.Percent.FloatString(0), emergency.From, emergency.To)
	fmt.Fprintf(out, "%-26s %16s %16s %16s\n", "NIVEL", "CORRESPONDE", "A LA NACIÓN", "QUEDA")

	for _, line := range emergency.Lines {
		fmt.Fprintf(out, "%-26s %16s %16s %16s\n", line.Label, engine.Format2(line.Owed), engine.Format2(line.Redirected), engine.Format2(line.Delivered))
	}

	fmt.Fprintf(out, "%-26s %16s %16s\n", "Total que suma el nivel nacional", "", engine.Format2(emergency.ToNation))

	return nil
}

func setMonth(out io.Writer, db *store.Store, month, convention string) error {
	if month == "" || convention == "" {
		return errors.New("faltan -month y -convention\n" + usage)
	}

	if err := app.SetConvention(db, month, convention); err != nil {
		return err
	}

	fmt.Fprintf(out, "La convención de %s va a: %s.\n", month, convention)

	return nil
}

func declareEmergency(out io.Writer, db *store.Store, from, to, percent, on, reason string) error {
	value, ok := new(big.Rat).SetString(percent)
	if !ok {
		return fmt.Errorf("-percent debe ser un número, por ejemplo 50: %q", percent)
	}

	emergency := engine.Emergency{From: from, To: to, Percent: value}

	for _, name := range strings.Split(on, ",") {
		if strings.TrimSpace(name) != "" {
			emergency.Levels = append(emergency.Levels, engine.Level(strings.TrimSpace(name)))
		}
	}

	id, err := app.DeclareEmergency(db, emergency, reason)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Emergencia %d declarada: %s a %s, %s %% de los diezmos.\n", id, from, to, percent)

	return nil
}

func revokeEmergency(out io.Writer, db *store.Store, id int64, reason string) error {
	if err := app.RevokeEmergency(db, id, reason); err != nil {
		return err
	}

	fmt.Fprintf(out, "Emergencia %d revocada.\n", id)

	return nil
}

func listEmergencies(out io.Writer, db *store.Store) error {
	records, err := app.Emergencies(db)
	if err != nil {
		return err
	}

	for _, record := range records {
		status := "vigente"
		if record.Revoked {
			status = "REVOCADA: " + record.RevokedReason
		}

		levels := make([]string, len(record.Emergency.Levels))
		for i, level := range record.Emergency.Levels {
			levels[i] = string(level)
		}

		fmt.Fprintf(out, "%d  %s a %s  %s %%  %s  %s\n    %s\n", record.ID, record.Emergency.From, record.Emergency.To,
			record.Emergency.Percent.FloatString(0), strings.Join(levels, ","), status, record.Reason)
	}

	return nil
}

func importPlantilla(out io.Writer, db *store.Store, options app.PlantillaOptions) error {
	summary, err := app.ImportPlantilla(db, options)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Plantilla importada: %s, %d pastores.\n", summary.Month, summary.Pastors)

	for _, issue := range summary.Issues {
		fmt.Fprintf(out, "  [aviso] fila %d: %s\n", issue.Row, issue.Message)
	}

	return nil
}

// defaultPort es el puerto por defecto del servidor local (solo 127.0.0.1).
const defaultPort = 8765

// serve abre la interfaz local en el navegador: un servidor solo en 127.0.0.1 con un código de
// acceso por ejecución, que se cierra con el botón "Salir de SAFIPUV" o con Ctrl+C.
//
// Solo se permite una instancia. Antes de arrancar el servidor se adquiere el bloqueo con
// TryLock: si ya hay una instancia viva, se abre el navegador contra ella y se sale con
// código 0 sin arrancar otro servidor.
func serve(out io.Writer, db *store.Store, dataDir string, port int, noBrowser bool) error {
	// Registro rotado en la carpeta de datos: todos los errores del servidor se escriben en
	// DataDir/registro.log (rotación a 1 MB).
	logFile, err := platform.OpenLog()
	if err != nil {
		return fmt.Errorf("no se pudo abrir el registro de eventos: %w", err)
	}
	defer logFile.Close()

	// Útil para pruebas y diagnóstico: arranca sin abrir el navegador.
	noBrowser = noBrowser || os.Getenv("SAFIPUV_NO_BROWSER") != ""

	platform.Logf("inicio: versión %s, datos en %s", version, dataDir)

	// Tras una actualización, el ejecutable anterior quedó apartado como .old: se borra.
	if exe, exeErr := os.Executable(); exeErr == nil {
		update.CleanOld(exe)
	}

	// Puerto y bloqueo de instancia única. Si esta copia nació de una actualización, la anterior todavía se está
	// cerrando: se espera (hasta 30 s) a que suelte el bloqueo en vez de dar el programa por ya abierto.
	deseado := port
	port, lock, err := reservarPuerto(deseado)

	if os.Getenv("SAFIPUV_REINICIO") != "" {
		limite := time.Now().Add(30 * time.Second)
		for err != nil && instanciaViva(err) && time.Now().Before(limite) {
			time.Sleep(300 * time.Millisecond)
			port, lock, err = reservarPuerto(deseado)
		}
	}

	if err != nil {
		if instanciaViva(err) {
			existing := puertoDeInstanciaExistente(err)
			_ = platform.OpenBrowser(fmt.Sprintf("http://127.0.0.1:%d/", existing))
			platform.Logf("otra instancia de SAFIPUV ya corre en el puerto %d; se abre el navegador y se sale con código 0", existing)
			return nil
		}

		return err
	}
	defer lock.Unlock()

	server, err := web.New(web.Config{
		Store:     db,
		Port:      port,
		Version:   version,
		NoBrowser: noBrowser,
		Log:       logFile,
		DataDir:   dataDir,
	})
	if err != nil {
		return err
	}

	if err := server.Start(); err != nil {
		return fmt.Errorf("no se pudo iniciar el servidor web: %w", err)
	}

	fmt.Fprintf(out, "SAFIPUV está abierto en %s\nCódigo de acceso: %s\n", server.EntryURL(), server.Code())
	fmt.Fprintln(out, "Cierre con el botón 'Salir de SAFIPUV' o con Ctrl+C.")

	// Nota de diseño (requisito 8): el código de acceso no se persiste. El navegador se
	// autentica solo con la cookie de sesión (TTL 12 h). El código viaja una sola vez en la
	// URL (/?codigo=...) y se canjea por esa cookie. Al cerrar el navegador y volver a abrir
	// el programa, TryLock detecta la instancia viva, abre el navegador contra ella y la
	// sesión (o un código nuevo si expiró) da acceso. El tesorero nunca copia ni pega nada.
	if !noBrowser {
		if err := server.OpenBrowser(); err != nil {
			fmt.Fprintf(out, "No pude abrir el navegador: %v\n", err)
			platform.Logf("no se pudo abrir el navegador: %v", err)
		}
	}

	return server.Wait()
}

// reservarPuerto elige el puerto de escucha y adquiere el bloqueo de instancia única.
//
//   - Puerto 0 (o sin -port): se usa 8765 por defecto.
//   - Si ya hay una instancia de SAFIPUV viva, TryLock devuelve un error que la identifica;
//     el llamante abre el navegador contra su puerto y sale con código 0.
//   - Si el puerto lo ocupa otro programa (no SAFIPUV), se prueba con puerto 0 y el SO elige
//     uno libre.
func reservarPuerto(deseado int) (int, *platform.Lock, error) {
	if deseado == 0 {
		deseado = defaultPort
	}

	lock, err := platform.TryLock(deseado)
	if err != nil {
		return 0, nil, err
	}

	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", deseado))
	if err != nil {
		if !puertoEnUso(err) {
			lock.Unlock()
			return 0, nil, err
		}

		// Otro programa ocupa el puerto: probar puerto 0 (el SO elige uno libre).
		lock.Unlock()
		listener, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, nil, fmt.Errorf("no se pudo abrir el servidor: %w", err)
		}
		actual := listener.Addr().(*net.TCPAddr).Port
		listener.Close()

		lock, err = platform.TryLock(actual)
		if err != nil {
			return 0, nil, err
		}

		return actual, lock, nil
	}
	listener.Close()
	return deseado, lock, nil
}

var puertoInstanciaRe = regexp.MustCompile(`puerto (\d+)`)

func instanciaViva(err error) bool {
	return err != nil && strings.Contains(err.Error(), "ya hay una instancia")
}

func puertoDeInstanciaExistente(err error) int {
	m := puertoInstanciaRe.FindStringSubmatch(err.Error())
	if len(m) < 2 {
		return 0
	}
	p, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return p
}

func puertoEnUso(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "address in use") ||
		strings.Contains(msg, "address already in use") ||
		strings.Contains(msg, "uso de una dirección") ||
		strings.Contains(msg, "solo un uso de cada")
}

func printChain(out io.Writer, db *store.Store) error {
	rows, err := db.Ledger()
	if err != nil {
		return err
	}

	months, breaks := accounting.Chain(rows)

	fmt.Fprintf(out, "%-8s %-8s %16s %16s %16s %16s\n", "MES", "MONEDA", "APERTURA", "INGRESOS", "EGRESOS", "CIERRE")

	for _, month := range months {
		for _, line := range []struct {
			currency                          string
			opening, income, expense, closing *big.Rat
		}{
			{"Bs", month.Opening.VES, month.Income.VES, month.Expense.VES, month.Closing.VES},
			{"USD", month.Opening.USD, month.Income.USD, month.Expense.USD, month.Closing.USD},
			{"COP", month.Opening.COP, month.Income.COP, month.Expense.COP, month.Closing.COP},
		} {
			fmt.Fprintf(out, "%-8s %-8s %16s %16s %16s %16s\n", month.Month, line.currency,
				engine.Format2(line.opening), engine.Format2(line.income), engine.Format2(line.expense), engine.Format2(line.closing))
		}
	}

	if len(breaks) == 0 {
		fmt.Fprintf(out, "\nLa cadena de saldos cuadra: %d meses.\n", len(months))

		return nil
	}

	fmt.Fprintf(out, "\nRupturas de la cadena (%d):\n", len(breaks))

	for _, item := range breaks {
		fmt.Fprintf(out, "  %s\n", item)
	}

	return nil
}

func setOpening(out io.Writer, db *store.Store, month, ves, usd, cop string) error {
	if month == "" {
		return errors.New("falta -month\n" + usage)
	}

	balance, err := app.ParseCLIBalance(ves, usd, cop)
	if err != nil {
		return err
	}

	if err := app.SetOpening(db, month, balance); err != nil {
		return err
	}

	fmt.Fprintf(out, "Apertura de %s: %s Bs, %s USD, %s COP.\n", month, engine.Format2(balance.VES), engine.Format2(balance.USD), engine.Format2(balance.COP))

	return nil
}

func post(out io.Writer, db *store.Store, posting store.Posting, ves, usd, cop string) error {
	if posting.Month == "" || posting.Code == "" {
		return errors.New("faltan -month y -code\n" + usage)
	}

	amount, err := app.ParseCLIBalance(ves, usd, cop)
	if err != nil {
		return err
	}

	posting.Amount = amount

	id, err := app.PostEntry(db, posting)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Asiento %d registrado: %s en %s.\n", id, strings.ToUpper(posting.Code), posting.Month)

	return nil
}

func unpost(out io.Writer, db *store.Store, id int64) error {
	if err := app.Unpost(db, id); err != nil {
		return err
	}

	fmt.Fprintf(out, "Asiento %d quitado.\n", id)

	return nil
}

func printStatement(out io.Writer, db *store.Store, month string) error {
	if month == "" {
		return errors.New("falta -month\n" + usage)
	}

	result, err := app.Statement(db, month)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Contabilidad de %s (%s a %s)\n\n", month, result.Statement.From.Format("2006-01-02"), result.Statement.To.Format("2006-01-02"))
	fmt.Fprintf(out, "%-7s %-26s %16s %14s %18s\n", "CUENTA", "REFERENCIA", "BOLÍVARES", "DÓLARES", "PESOS")

	for _, item := range result.Statement.Lines {
		fmt.Fprintf(out, "%-7s %-26s %16s %14s %18s\n", item.Code, item.Reference, engine.Format2(item.VES), engine.Format2(item.USD), engine.Format2(item.COP))
	}

	fmt.Fprintf(out, "\n%-34s %16s %14s %18s\n", "APERTURA", engine.Format2(result.Opening.VES), engine.Format2(result.Opening.USD), engine.Format2(result.Opening.COP))
	fmt.Fprintf(out, "%-34s %16s %14s %18s\n", "INGRESOS (sin la apertura)", engine.Format2(result.Income.VES), engine.Format2(result.Income.USD), engine.Format2(result.Income.COP))
	fmt.Fprintf(out, "%-34s %16s %14s %18s\n", "EGRESOS", engine.Format2(result.Expense.VES), engine.Format2(result.Expense.USD), engine.Format2(result.Expense.COP))
	fmt.Fprintf(out, "%-34s %16s %14s %18s\n", "SALDO", engine.Format2(result.Closing.VES), engine.Format2(result.Closing.USD), engine.Format2(result.Closing.COP))

	return nil
}

func exportAccounting(out io.Writer, db *store.Store, month, template, outPath, sector string) error {
	if month == "" || template == "" || outPath == "" {
		return errors.New("faltan -month, -template y -out\n" + usage)
	}

	result, err := db.Statement(month)
	if err != nil {
		return err
	}

	result.Statement.Sector = sector

	if err := contabilidad.Write(template, outPath, result.Statement); err != nil {
		return err
	}

	fmt.Fprintf(out, "Hoja de %s escrita en %s: %d cuentas.\n", month, outPath, len(result.Statement.Lines))

	return nil
}

// remittanceNames son los nombres de las cuentas de deducción en el plan de sector de v4.
var remittanceNames = map[string]string{
	engine.AccountDistrict: "DEDUCCIÓN DISTRITAL",
	engine.AccountRegion:   "DEDUCCIÓN REGIONAL",
	engine.AccountNation:   "DEDUCCIÓN NACIONAL",
}

func suggest(out io.Writer, db *store.Store, month, currency string, post bool) error {
	if month == "" {
		return errors.New("falta -month\n" + usage)
	}

	suggestions, err := app.Suggestions(db, month, currency)
	if err != nil {
		return err
	}

	if len(suggestions) == 0 {
		fmt.Fprintf(out, "El mes %s no tiene nada que enviar.\n", month)

		return nil
	}

	unit := strings.ToUpper(suggestions[0].Currency)

	fmt.Fprintf(out, "Envíos sugeridos de %s, en %s (el reparto se calcula en bolívares exactos).\n\n", month, unit)
	fmt.Fprintf(out, "%-7s %-9s %-46s %16s %16s\n", "CUENTA", "DESTINO", "DESCRIPCIÓN", "BOLÍVARES", unit)

	labels := map[engine.Level]string{engine.LevelDistrict: "Distrito", engine.LevelRegion: "Región", engine.LevelNation: "Nacional"}
	total := new(big.Rat)

	for _, item := range suggestions {
		description := item.Note
		if description == "" {
			description = remittanceNames[item.Code]
		}

		total.Add(total, item.Paid)
		fmt.Fprintf(out, "%-7s %-9s %-46s %16s %16s\n", item.Code, labels[item.Level], description, engine.Format2(item.Amount), engine.Format2(item.Paid))
	}

	fmt.Fprintf(out, "%-7s %-9s %-46s %16s %16s\n", "", "", "TOTAL A ENVIAR", "", engine.Format2(total))

	if !post {
		fmt.Fprintf(out, "\nNo se asentó nada. Con -post se asienta en la contabilidad de %s.\n", month)

		return nil
	}

	ids, err := app.PostSuggestions(db, month, currency)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "\n%d asientos registrados (del %d al %d). Quítelos con unpost si se equivocó.\n", len(ids), ids[0], ids[len(ids)-1])

	return nil
}

// parseNames lee «1=Ofrenda regional;2=Evangelismo» como casilla → descripción; lo que no se entiende se ignora.
func parseNames(text string) map[int]string {
	names := map[int]string{}

	for _, pair := range strings.Split(text, ";") {
		slot, name, ok := strings.Cut(pair, "=")
		number, err := strconv.Atoi(strings.TrimSpace(slot))

		if ok && err == nil && number > 0 && strings.TrimSpace(name) != "" {
			names[number] = strings.TrimSpace(name)
		}
	}

	return names
}
