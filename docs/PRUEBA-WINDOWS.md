# Prueba en Windows 11 — SAFIPUV Fase 6

Esta lista de verificación está pensada para que el dueño la corra en una máquina Windows 11 real (o en una máquina virtual). Desde macOS no se puede ejecutar el archivo `.exe`, por lo que todo lo que implique abrir y usar `safipuv.exe` queda pendiente de verificar en Windows.

---

## A. Lo verificado aquí (en macOS, compilación y pruebas de Go)

Lo siguiente ya se verificó en esta máquina de desarrollo (macOS), compilando para Windows y ejecutando las pruebas de Go:

- ✅ Compilación a Windows sin cgo: `GOOS=windows GOARCH=amd64 CGO_ENABLED=0`
- ✅ 168 pruebas pasando con `go test ./...` (165 originales + 3 nuevas de la fase 6)
- ✅ `go vet ./...` limpio
- ✅ `gofmt` limpio
- ✅ Reproducibilidad: dos compilaciones del mismo commit dan el mismo hash SHA256
- ✅ `SHA256SUMS.txt` generado en `dist/`
- ⏳ Pantallas nuevas incluidas en la auditoría de desbordamiento (pendiente de ejecutar en Windows)

---

## B. Queda por verificar en Windows 11 (máquina real o VM)

Marque cada ítem con **Sí** o **No** en la columna "Observado". Todas las pruebas se hacen haciendo doble clic en `safipuv.exe`.

**Antes de todo:** el doble clic lanza el programa **sin argumentos** y debe arrancar el servidor (en `safipuv-001` esto fallaba en silencio). Tras el primer arranque debe existir `%LOCALAPPDATA%\SAFIPUV\registro.log` con una línea «inicio: versión safipuv-NNN». Si no abre nada, esa línea y el cuadro de error son la pista.

| # | Paso | Resultado esperado | Observado (□ Sí □ No) |
|---|------|-------------------|----------------------|
| 1 | Doble clic en `safipuv.exe` | Se abre el navegador (Edge) y ya está autenticado, sin pedir usuario ni contraseña | □ Sí □ No |
| 2 | Al abrir, la URL lleva `?codigo=XXXXXXXX` | Tras unos segundos, la URL ya no muestra el código | □ Sí □ No |
| 3 | El tesorero abre la aplicación | No tuvo que copiar ni escribir ningún código de acceso | □ Sí □ No |
| 4 | Doble clic mientras SAFIPUV ya está corriendo | No arranca una segunda instancia; se abre el navegador contra la instancia existente | □ Sí □ No |
| 5 | Cerrar el navegador y hacer doble clic otra vez | Se reabre el navegador y el usuario sigue autenticado | □ Sí □ No |
| 6 | Botón "Salir de SAFIPUV" | La aplicación se apaga con orden, aparece el mensaje "SAFIPUV se ha cerrado" y se puede cerrar la ventana | □ Sí □ No |
| 7 | Ejecutar `safipuv.exe` | No aparece ninguna ventana negra de consola | □ Sí □ No |
| 8 | Revisar `%LOCALAPPDATA%\SAFIPUV\` | Existen `datos.sqlite`, `registro.log` y la carpeta `copias\` | □ Sí □ No |
| 9 | Hacer una importación y salir de la aplicación | Se crea una copia automática antes de importar y otra al salir | □ Sí □ No |
| 10 | Pantalla "Copias" | Muestra la lista de copias con fecha y tamaño; permite restaurar con confirmación | □ Sí □ No |
| 11 | Ejecutar SAFIPUV con el puerto 8765 ocupado por otro programa | La aplicación elige un puerto libre automáticamente | □ Sí □ No |
| 12 | Si SAFIPUV no abre | Se crea `registro.log` con el error; si aparece SmartScreen, se elige "Más información → Ejecutar de todas formas" | □ Sí □ No |
| 13 | Comparar el hash del `.exe` | El SHA256 del archivo coincide con el de `SHA256SUMS.txt` | □ Sí □ No |
| 14 | Ver la versión en el pie de la interfaz y ejecutar `safipuv.exe version` | Se muestra la versión de la aplicación en ambos lugares | □ Sí □ No |

---

## C. Notas importantes

- El archivo `safipuv.exe` **no está firmado digitalmente**. La primera vez que se ejecute, Windows SmartScreen mostrará una advertencia. Para continuar, haga clic en "Más información" y luego en "Ejecutar de todas formas".
- Desde macOS no se pudo ejecutar el archivo `.exe`. Esta lista es para que el dueño la corra en Windows 11, ya sea en una máquina real o en una máquina virtual.
