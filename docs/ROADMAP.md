# Roadmap de safipuv-offline

**Estado al 27 de noviembre de 2026: las fases 0 a 5 están hechas y probadas con el libro real del tesorero; la fase 6 está hecha (ejecutable de Windows 11, construcción automática, instalación en %LOCALAPPDATA%\SAFIPUV, copias automáticas, pantalla Copias, botón Salir, errores 500 genéricos, descargas sin temporal público); queda la fase 7.**

`safipuv-offline` es el puesto de trabajo del tesorero sectorial sin internet, en Windows. Reemplaza el libro de macros
(`NUEVA APP TESORERIA`) y produce los mismos números que SAFIPUV v4, con sus mismas cuentas, para que lo que el tesorero
lleva en su computador cuadre con lo que después se carga en v4.

## Avance

| Fase | Entrega | Estado |
|------|---------|--------|
| 0 | Especificación del libro del tesorero y plan | Hecha |
| 1 | Motor de cálculo del reporte mensual (`engine`) | Hecha |
| 2 | Lectura del libro, base SQLite e importación de la plantilla de v4 | Hecha |
| 3 | Contabilidad mensual, emergencia económica y envíos sugeridos | Hecha |
| 4 | Vistas derivadas (fondos, matriz por pastor, lista de la Única) y asientos con fecha y concepto | Hecha |
| 5 | Interfaz local en el navegador | Hecha |
| 6 | Ejecutable para Windows y construcción automática | Hecha |
| 7 | Piloto con un sector | Pendiente |

## Lo que ya hace

| Comando | Para qué sirve |
|---------|----------------|
| `import-book` | Trae el historial del libro del tesorero a la base |
| `import-plantilla` | Trae un mes de la plantilla de importación de reportes de v4 |
| `report` | Calcula el reporte y el reparto entre sector, distrito, región y nación |
| `serve` | Abre la interfaz local en el navegador (`-db DATOS.sqlite [-port N] [-no-browser]`): solo escucha en 127.0.0.1, puerto 8765 por defecto (si está ocupado, elige uno libre), una sola instancia (archivo de bloqueo), código de acceso por ejecución que se canjea por cookie y la URL se limpia, datos en `%LOCALAPPDATA%\SAFIPUV\`, copias automáticas (últimas 10), pantalla "Copias" con restauración, botón "Salir de SAFIPUV" (apagado ordenado), y cierra con Ctrl+C |
| `set-month` | Fija a qué nivel va la convención de un mes |
| `declare-emergency`, `revoke-emergency`, `emergencies` | Configura la emergencia económica (solo los diezmos) |
| `set-opening`, `post`, `unpost` | Saldo de apertura y asientos manuales del mes; `post` acepta `-date` y `-concept` |
| `postings` | Los asientos de un mes con su número, fecha, concepto y referencia |
| `statement`, `chain` | Contabilidad del mes y cadena de saldos |
| `export-accounting` | Escribe la hoja oficial `contabilidad-sectorial.xlsx` |
| `suggest` | Qué enviar al distrito, la región y la nación, con la emergencia; con `-post` lo asienta |
| `set-fund-opening`, `fund` | Saldo con que arranca un fondo (ABISOP, campamento, Única) y su estado mes a mes con el detalle de cada salida |
| `matrix` | Una ofrenda de un año por pastor y por mes (reemplaza Fondos Anexos); con `-out`, a Excel |
| `unica` | Lo que entregó cada pastor y su 50 %, con columna de firma (reemplaza el control de la Única); con `-out`, a Excel |

## Decisiones que no cambian

| Tema | Decisión |
|------|----------|
| Aritmética | Exacta (`math/big.Rat`); nunca coma flotante. Se redondea a centavos solo al asentar |
| Cuentas | Solo las del plan de sector de v4: ingresos `I-100` a `I-112` y egresos `E-121` a `E-142` |
| Envíos | `E-121` distrito, `E-122` región, `E-123` nación; la emergencia no tiene cuenta propia: va en `E-123` con descripción «EMERGENCIA ECONÓMICA · …» |
| Emergencia | Alcanza solo los diezmos, igual que en v4 |
| Ingresos | Se asientan en bruto y por tipo, en la moneda en que se recibieron |
| Meses del libro | Se importan como historia; su contabilidad no se reconstruye ni se vuelve a asentar, y no reciben asientos nuevos |
| Un solo registro | No hay contabilidad paralela: los fondos, la matriz y la lista de la Única se calculan con los reportes y los asientos. El único dato propio de un fondo es su saldo de apertura |
| Pastor | Es su cédula o, en el historial del libro, su nombre; la iglesia es solo un dato para mostrar |
| Datos reales | Nunca al repositorio: el libro, las hojas y las bases están en `.gitignore` |
| Fuente de verdad | v4. Ante una duda se confirma contra su código y su plan de cuentas |
| Interfaz local | Escucha solo en 127.0.0.1; código de acceso al arrancar, cookie de sesión HttpOnly y SameSite=Strict, CSRF por sesión con verificación de Origin y de Host, sin CORS. Todo (pantillas, CSS, JS, fuentes) va dentro del ejecutable con `embed`: sin internet ni instalaciones |
| Registros del servidor | Solo método, ruta y estado: nunca cédulas, nombres ni montos |
| Formato del dinero en la web | Venezolano (1.234,56) con el código de la moneda visible; por debajo sigue siendo `big.Rat` exacto |
| Carpeta de datos | `%LOCALAPPDATA%\SAFIPUV\` en Windows (`datos.sqlite`, `registro.log`, `copias\`); nunca junto al `.exe` ni en el repositorio |
| Código de acceso | Por ejecución, no persistente; viaja una vez en la URL (`?codigo=`), se canjea por cookie HttpOnly SameSite=Strict y la URL se limpia |
| Instancia única | Archivo de bloqueo con puerto y PID; segundo doble clic reabre lo existente; lock huérfano se reemplaza |
| Puerto | 8765 por defecto; si está ocupado, elige uno libre; solo `127.0.0.1` |
| Copias de seguridad | `VACUUM INTO` antes de cada importación y al salir; conserva las últimas 10 en `copias\` |
| Errores 500 | Mensaje genérico en español con identificador de incidente; el detalle va al registro, nunca al navegador |
| Descargas Excel | Escritura directa al `ResponseWriter` o temporal en la carpeta de datos, siempre borrado, nunca en carpeta pública |
| Ejecutable Windows | Un solo `safipuv.exe`, `-ldflags "-H=windowsgui"` (sin consola), icono y metadatos, sin firma (SmartScreen se resuelve con instrucciones) |
| Construcción | `tools/build-windows.sh` y `make windows`: `go vet`, `go test`, `gofmt`, build reproducible (`-trimpath`, `-s -w`), `SHA256SUMS.txt` |

## Cómo se verifica

Las pruebas con datos de muestra corren siempre (`go test ./...`). Las de conformidad contra los archivos reales se
activan con variables de entorno y se omiten si faltan:

| Variable | Archivo |
|----------|---------|
| `SAFIPUV_BOOK` | El libro del tesorero (`.xlsm`) |
| `SAFIPUV_GOLDEN` | Los valores esperados que extrae `tools/extract_golden.py` |
| `SAFIPUV_PLANTILLA` | La plantilla de importación de reportes de v4 |
| `SAFIPUV_CONTABILIDAD` | La hoja oficial `contabilidad-sectorial.xlsx` |

Lo comprobado hoy contra el libro real:

- El reporte de julio coincide valor por valor.
- La cadena de saldos de enero a septiembre no se rompe.
- Lo que se sugiere enviar de mayo a julio coincide con lo que el tesorero envió, dentro del redondeo que él aplica.
- Lo enviado a ABISOP de enero a septiembre es lo que dice la contabilidad del libro: 6.604.800 pesos y 756 dólares.
- La lista de entrega de la Única da lo mismo que su hoja de control, pastor por pastor (37 con entrega).

Lo comprobado en la fase 5, parte 1 (interfaz local):

- `go test ./...`, `go vet ./...` y `gofmt` en verde, incluida la prueba de conformidad: cada número que imprime
  `report` está en la página del mes con el mismo valor (formateado a la venezolana), sobre datos de `internal/sample`.
- Pruebas con `httptest` del flujo del código de acceso y la cookie, el rechazo de `Host` ajeno, CSRF y `Origin`,
  las cabeceras de seguridad, el 404 en meses inexistentes, la importación correcta y sus rechazos (formato, archivo
  roto, archivo de más de 20 MB) y que el temporal siempre se borra.
- `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...` compila sin cgo.
- La auditoría visual se ejecuta con `go run ./tools/sampledb -out /tmp/demo.sqlite`, `serve` y
  `NODE_PATH="$(npm root -g)" node tools/overflow_audit.mjs http://127.0.0.1:PUERTO CÓDIGO`. Mide el borde real de cada elemento visible,
  no `document.documentElement.scrollWidth`, en 360, 390, 768, 1024, 1280 y 1920 px. Toda pantalla nueva debe agregarse
  a la lista de rutas de `tools/overflow_audit.mjs`, igual que en la verificación de v4.
- Capturas con Chrome sin pantalla del Inicio, el reporte y la importación a 390, 768 y 1280 px, en claro y en oscuro:
  cero desbordamiento horizontal en los 18 casos, la fuente Inter carga desde el ejecutable y las tablas se apilan como
  tarjetas en el ancho angosto. Las capturas quedan fuera del repositorio (se generan al verificar).
- `serve` se probó de punta a punta con curl: puerto al azar, código en la URL, cookie de sesión, 403 con `Host`
  ajeno, cabeceras, 404, archivos estáticos servidos con su tipo, registros de solo método/ruta/estado y cierre
  ordenado con SIGTERM.

Lo comprobado en la fase 5, parte 2:

- Contabilidad y apertura exactas por cuenta y moneda; asientos manuales con fecha, concepto, referencia, registro y anulación confirmada; meses del libro en modo historial y sin formularios de mutación.
- Cadena de saldos con rupturas destacadas (mes, moneda, esperado, encontrado y diferencia), envíos sugeridos en VES/USD/COP con emergencia, ya pagado, vista previa y confirmación; el almacén rechaza el doble envío.
- Declaración, historial y revocación confirmada de emergencias; las operaciones de la terminal y la web comparten `internal/app`.
- `go test ./...`, `go vet ./...`, `gofmt`, `git diff --check` y `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...` en verde.
- La corrección de desbordamientos añade `tools/sampledb` y `tools/overflow_audit.mjs`, con datos inventados y sin
  dependencias de compilación. La auditoría recorre Inicio, Importar, Cadena, Emergencia y las cuatro pantallas de cada mes;
  comprueba todos los elementos visibles a los seis anchos y termina con `con desborde: 0` cuando no encuentra recortes.
- **Revisión independiente hecha** (agente revisor sobre el diff de los tres commits, con `go test ./...` y el
  servidor en vivo): sin hallazgos altos. Atendidos: código de acceso de 8 dígitos con freno a la fuerza bruta y
  sesiones con caducidad de 12 h. Quedaron como notas aceptadas: el código viaja una vez en la URL al abrir el
  navegador (luego se canjea por la cookie y el log no registra la query), el CSRF de la importación se verifica
  tras parsear el multipart (el chequeo de Origin va antes y bloquea el POST ajeno), y `FromBook` se infiere de
  que la plantilla siempre deja filas en `report_rows` (invariante que imponen `plantilla.Read` e `ImportBook`).

### Corrección de la fase 5, parte 2: desbordamientos y auditoría

La auditoría visual detectó que `html.scrollWidth` no era suficiente porque `html` y `body` usan `overflow-x: clip`.
Se corrigieron los dos casos medidos: la navegación ahora se acomoda en pantallas de 360 px y las tablas pasan a
tarjetas mediante consultas de contenedor antes de que una tabla densa corte sus últimas columnas. Los formularios
conservan el resumen `aria-live` y además muestran cada error junto a su campo, con `aria-invalid` y
`aria-describedby`.

La auditoría permanente usa una base inventada y Puppeteer:

```bash
go run ./tools/sampledb -out /tmp/safipuv-demo.sqlite
safipuv-offline serve -db /tmp/safipuv-demo.sqlite -no-browser
node tools/overflow_audit.mjs http://127.0.0.1:PUERTO CÓDIGO
```

Recorre Inicio, Importar, Cadena, Emergencia y las cuatro pantallas de cada mes de la base demo a 360, 390, 768,
1024, 1280 y 1920 px. Mide el borde real de cada elemento visible, no `document.documentElement.scrollWidth`, e
imprime `con desborde: 0` cuando no encuentra recortes. Toda pantalla nueva debe agregarse a la lista de rutas de
`tools/overflow_audit.mjs`, igual que en SAFIPUV v4.

La auditoría requiere Puppeteer disponible para Node y una instalación de Chrome/Chromium solo para verificar; no es
una dependencia de la compilación de Go ni se agrega a `package.json`.

## Lo comprobado en la fase 6 (ejecutable Windows 11)

- `internal/platform/` (rutas `%LOCALAPPDATA%\SAFIPUV\`, bloqueo de instancia, `MessageBoxW` sin cgo, log con rotación, abrir navegador): 8 pruebas unitarias, `go vet` y `go build` en verde.
- Errores 500 genéricos con identificador de incidente (`TestError500DoesNotLeakInternalDetails`): el navegador ve solo el mensaje genérico, el detalle va al registro.
- Descargas Excel sin temporal público (`TestExcelDownloadNoPublicTempFile`): escritura directa o temporal en carpeta de datos, siempre borrado.
- `cmd/safipuv-offline/`: carpeta de datos por defecto, canje de código con redirección sin código (`TestCanjeDeCodigoRedirigeSinCodigo`), `serve` usa `DataDir` sin `-db` (`TestServeUsaDataDirCuandoNoHayDb`).
- `internal/web/copias.go` + `store/backup.go`: copias con `VACUUM INTO`, poda a 10, restauración con copia previa y validación de base (`TestBackupVacuumIntoAndPruneTo10`, `TestRestoreRejectsInvalidDatabase`, `TestRestoreKeepsPreviousCopy`, `TestWelcomeScreenEmptyDatabase`).
- `go test ./...` → **168 pruebas pasando** (165 originales + 3 nuevas), `go vet ./...` limpio, `gofmt` limpio.
- `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...` compila sin cgo.
- `tools/build-windows.sh` y `make windows`: build reproducible, mismo hash SHA256 en dos compilaciones, `dist/safipuv.exe`, `dist/safipuv-NNN.zip (NNN = número de compilación: safipuv-001, safipuv-002…)`, `dist/SHA256SUMS.txt`, `dist/LEEME.txt`.
- `docs/LEEME.txt`, `docs/INSTALACION-WINDOWS.md`, `docs/PRUEBA-WINDOWS.md` entregados.
- `docs/ROADMAP.md` actualizado: fase 6 marcada como hecha.

## Siguientes pasos

- [x] **Fase 4.** Vistas derivadas y asientos con fecha y concepto, en lugar de Fondos Anexos y de la hoja de control.
- [~] **Fase 5.** Interfaz local en el navegador: la terminal es solo para quien construye el programa.
  - [x] **Parte 1.** Esqueleto y reportes del mes: `serve`, Inicio, reporte, importar un mes y fijar la convención.
  - [x] **Parte 2.** Contabilidad, apertura, asientos, cadena, envíos sugeridos y emergencia económica en la interfaz; con PRG, confirmaciones, protección contra doble envío y pruebas httptest.
  - [x] **Parte 3.** Fondos, matriz, Única y exportaciones a Excel desde la interfaz.
- [~] **Fase 6.** Ejecutable de Windows, con construcción automática y sin instalar nada más.
  - [x] Implementación completa (ejecutable, instancia única, copias, pantallas, errores 500, build reproducible, docs).
  - [ ] **Prueba en Windows 11 real:** ejecutar `docs/PRUEBA-WINDOWS.md` en una máquina o VM Windows 11 (no se puede hacer desde macOS).
- [ ] **Fase 7.** Piloto con un sector y comparación mes contra mes con v4.

## Pendiente en Windows 11 (verificación manual)

Estos puntos solo se pueden validar en una máquina Windows 11 real o una VM:

- Doble clic en `safipuv.exe` abre el navegador (Edge) ya autenticado.
- La URL lleva `?codigo=` al abrir y se limpia tras el canje.
- El tesorero no copia ni escribe ningún código.
- Segundo doble clic mientras ya corre: no arranca otra instancia, abre el navegador contra la existente.
- Cerrar el navegador y hacer doble clic otra vez: se reabre autenticado.
- Botón "Salir de SAFIPUV": apaga con orden, confirma en pantalla, se puede cerrar la ventana.
- No hay ventana negra de consola (`-H=windowsgui`).
- Datos en `%LOCALAPPDATA%\SAFIPUV\`; copias automáticas y pantalla "Copias".
- Puerto 8765 por defecto; si está ocupado, elige uno libre.
- SmartScreen: "Más información → Ejecutar de todas formas" (exe no firmado todavía).
- SHA256 del `.exe` coincide con `SHA256SUMS.txt`.
- Versión visible en el pie de la interfaz y con `safipuv.exe version`.

## Pendientes menores

| Pendiente | Por qué |
|-----------|---------|
| Asociar el nombre del pastor con su cédula en el historial | El libro identifica por nombre; v4 y la plantilla, por cédula. Mientras tanto, dos pastores con el mismo nombre se suman |
| Exportar a Excel el estado de un fondo | Hoy `fund` solo imprime en la terminal |
| Separar `I-105` en los meses viejos del libro | El libro mezclaba Sede Nacional y Convención en una cuenta; v4 las separa |
| Exportar la plantilla de importación | Solo si el tesorero lo pide |
| Saldo de apertura de campamento y Única | Solo se conoce el de ABISOP; no se inventa, se deja en "Pendiente con el tesorero" |

## Puntos abiertos con el tesorero

Estos no son del programa: son datos que solo quien llevó el libro puede aclarar.

- Ofrenda Regional: el programa la sugiere enviar a la región en `E-122`, pero en mayo no se envió por esa cuenta.
- Confirmar con el tesorero si el «Reparto» debe seguir mostrándose solo en bolívares, aunque las ofrendas se muestren en tres monedas; por ahora se conserva el comportamiento de `report` y del libro.
- Junio, región: queda un resto de 4.098 pesos que no sale de ninguna línea del historial.
- Saldo de apertura de enero de 2026 y comprobantes de los envíos grandes del primer trimestre.
- Saldo con que abrieron el campamento y la Única el 1 de enero: solo se conoce el de ABISOP (818.717 pesos y 213 dólares).
- Los egresos de campamento que el tesorero anotó a mano en su hoja de control (8.217.000 pesos) no coinciden con los de su contabilidad (9.434.000): difieren en 6 de 10 meses. Parte puede ser fecha de pago contra mes contable.
- Su hoja de control reconoce al pastor por las primeras 11 letras del nombre, sin mirar la iglesia: dos pastores con nombres parecidos se sumarían.
- **Firmar el ejecutable** (certificado de firma de código): mejora futura que elimina el aviso de SmartScreen. Dejar la decisión al dueño.

## Pendientes menores

| Pendiente | Por qué |
|-----------|---------|
| Asociar el nombre del pastor con su cédula en el historial | El libro identifica por nombre; v4 y la plantilla, por cédula. Mientras tanto, dos pastores con el mismo nombre se suman |
| Exportar a Excel el estado de un fondo | Hoy `fund` solo imprime en la terminal |
| Separar `I-105` en los meses viejos del libro | El libro mezclaba Sede Nacional y Convención en una cuenta; v4 las separa |
| Exportar la plantilla de importación | Solo si el tesorero lo pide |

## Puntos abiertos con el tesorero

Estos no son del programa: son datos que solo quien llevó el libro puede aclarar.

- Ofrenda Regional: el programa la sugiere enviar a la región en `E-122`, pero en mayo no se envió por esa cuenta.
- Confirmar con el tesorero si el «Reparto» debe seguir mostrándose solo en bolívares, aunque las ofrendas se muestren en tres monedas; por ahora se conserva el comportamiento de `report` y del libro.
- Junio, región: queda un resto de 4.098 pesos que no sale de ninguna línea del historial.
- Saldo de apertura de enero de 2026 y comprobantes de los envíos grandes del primer trimestre.
- Saldo con que abrieron el campamento y la Única el 1 de enero: solo se conoce el de ABISOP (818.717 pesos y 213 dólares).
- Los egresos de campamento que el tesorero anotó a mano en su hoja de control (8.217.000 pesos) no coinciden con los de
  su contabilidad (9.434.000): difieren en 6 de 10 meses. Parte puede ser fecha de pago contra mes contable.
- Su hoja de control reconoce al pastor por las primeras 11 letras del nombre, sin mirar la iglesia: dos pastores con
  nombres parecidos se sumarían.

## Actualización desde la interfaz

Hecha. Pantalla **Actualizaciones**: busca la última Release pública de GitHub (solo al pulsar), descarga el `.zip`, comprueba la firma ed25519 de `SHA256SUMS.txt` y las huellas del zip y del ejecutable, guarda una copia de seguridad, reemplaza el `.exe` (el anterior queda como `.old` y se borra al arrancar) y reabre el programa. No instala versiones iguales, anteriores ni de desarrollo; solo acepta direcciones `https` de GitHub; el zip solo puede traer `safipuv.exe`. El dueño publica con `make release`. Primera versión con esta función: la 006; las anteriores se actualizan a mano una vez.

## Panel, récord de pastores y plantillas

Hechos. **Panel** (`/panel`): ingresos, egresos y saldo de los últimos 12 meses por moneda (sin mezclarlas), con el mes de mayor ingreso y de mayor egreso, dos gráficas en SVG (sin librerías ni scripts) y la tabla de datos; en pantallas angostas quedan las cifras. **Récord de pastores** (`/pastores`): por año, en qué meses entregó cada pastor y cuánto en total por moneda, con Excel. **Plantillas**: `/plantillas/reportes.xlsx` es la plantilla de importación de reportes con el formato de v4 y los pastores de su último mes ya escritos; `/plantillas/contabilidad.xlsx` es la hoja oficial de contabilidad (una sola hoja, la misma que se exporta); desde la pantalla Asientos se importa **solo lo que trae en egresos** (uno por cuenta, todo o nada, con las cuentas con problema): los ingresos de la hoja se ignoran porque salen de los reportes, y la apertura se fija en Contabilidad.

## Circuito del mes: revisar, cambiar divisas, cerrar

Hechos. **Importar** muestra primero una revisión (lo recibido por ofrenda y moneda, pastores nuevos o cambiados, avisos) y solo guarda al confirmar. **Cambio de divisas** (pantalla Asientos): se entrega un monto en una moneda y se recibe otro en otra, sin sobregiro; el efecto va en el cierre y, con su signo, en I-112 de la hoja oficial. **Cierre del mes** (pestaña Cierre): guarda el saldo con que cierra, bloquea todo cambio del mes (reportes, asientos, cambios, pagos de deducciones; la garantía son disparadores de la base) y el mes siguiente abre con ese saldo. No cierra con saldo negativo en ninguna moneda ni sin apertura; si quedan deducciones por pagar hay que aceptarlo expresamente. Se puede reabrir (si el mes siguiente no está cerrado). Pendiente: la planilla de Tesorería Nacional (hoja REPORTE MENSUAL del libro) en dos modos, conversión completa o lo realmente recibido.
