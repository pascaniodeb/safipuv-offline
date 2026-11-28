# Instalación de SAFIPUV en Windows 11

SAFIPUV es el puesto de trabajo del tesorero sin internet. Es un solo archivo, `safipuv.exe`, para Windows 11 (64 bits). No necesita instalador, no necesita permisos de administrador y no necesita conexión a internet: todo funciona dentro de su computadora.

## 1. Antes de empezar

Antes de instalar, verifique lo siguiente:

1. Tiene una computadora con Windows 11 de 64 bits.
2. Tiene el archivo `safipuv.exe` (lo recibió en el paquete de entrega, junto con este documento).
3. No necesita instalar nada más: el programa es un solo archivo y funciona solo.
4. No necesita permisos de administrador para abrirlo.
5. No necesita internet: el programa no se conecta a ningún servidor externo.

## 2. Dónde guardar el programa

Puede guardar `safipuv.exe` donde le sea más cómodo: el Escritorio, Documentos, Descargas o una memoria USB.

Sugerencia: cree una carpeta llamada `SAFIPUV` dentro de Documentos y guarde el archivo ahí. Así lo encuentra siempre y no lo mezcla con otros archivos.

No hay instalador que ejecutar: solo guarda el archivo en la carpeta elegida y ya está listo para abrirlo.

## 3. Cómo abrirlo por primera vez

1. Haga doble clic en el archivo `safipuv.exe`.
2. La primera vez, el programa crea automáticamente su carpeta de datos (ver sección 6).
3. Se abre en su navegador de internet predeterminado (Edge, Chrome o el que use habitualmente).
4. Aparece en pantalla un código de acceso de 8 dígitos. Ese código le permite entrar al programa.
5. Si es la primera vez y su base está vacía, el programa le da la bienvenida y le explica cómo empezar.
6. El programa funciona solo dentro de su computadora, no se conecta a internet ni a ningún servidor externo.
7. Una sola instancia: si hace doble clic otra vez mientras el programa ya está abierto, no se abre una copia nueva. Se reabre el que ya tiene en ejecución.

## 4. El código de acceso (no copie nada)

Cada vez que arranca el programa, genera un código de acceso de 8 dígitos.

- Ese código viaja una sola vez en la dirección del navegador.
- El programa lo canjea por una marca de seguridad que guarda el navegador y, luego, limpia la dirección para que el código no quede visible.
- Usted no tiene que copiar nada, no tiene que escribir el código ni guardarlo en ningún lado.
- Si cierra el programa y lo vuelve a abrir, aparece un código nuevo de 8 dígitos.

## 5. SmartScreen — "Windows protegió su PC"

El ejecutable de SAFIPUV todavía no tiene firma digital de una empresa reconocida. Por eso, al abrirlo por primera vez, Windows puede mostrar un aviso que dice "Windows protegió su PC".

Si aparece ese aviso:

1. Haga clic en el botón **Más información**.
2. Haga clic en el botón **Ejecutar de todas formas**.
3. El programa se abrirá normalmente.

Para asegurarse de que el archivo es el auténtico y no fue modificado, puede comparar su "huella digital" (llamada SHA256) con la que viene en el archivo `SHA256SUMS.txt` del paquete de entrega:

- `safipuv.exe`: `8e954ab2980e8299ef25d2d6f142e02d2709381d0eaf51ddc973d5d5ec1257a1`
- `safipuv-NNN.zip`: `554e451c8c25dbf2602dd0e1fa01d993d4cfc4c70ee6faed7fdbfa12b2c6c5b7`

Si las huellas coinciden, el archivo es el correcto.

## 6. Dónde quedan sus datos y sus copias

El programa guarda toda su información en una carpeta de Windows:

`%LOCALAPPDATA%\SAFIPUV\`

Para llegar hasta ella:

1. Presione las teclas **Windows + R** al mismo tiempo.
2. Escriba `%LOCALAPPDATA%\SAFIPUV\` y presione Enter.
3. Se abrirá la carpeta con sus datos.

Dentro de esa carpeta encontrará:

- `datos.sqlite`: aquí guarda toda su información (reportes, asientos, fondos, etc.).
- `registro.log`: un registro de lo que hace el programa, útil si algo no funciona (ver sección 10). Se renueva solo para no crecer sin límite.
- `copias\`: una carpeta con las copias de seguridad automáticas.

El programa hace copias automáticas (las últimas 10) dentro de la carpeta `copias\`. Desde la pantalla "Copias" del programa puede ver la lista y restaurar una copia previa, siempre con una confirmación para no borrar nada por error.

## 7. Cómo hacer una copia de seguridad a mano

Además de las copias automáticas, le recomendamos hacer una copia a mano seguido, por ejemplo cada mes:

1. Abra la carpeta `%LOCALAPPDATA%\SAFIPUV\` (Windows + R, escriba la ruta y presione Enter).
2. Copie el archivo `datos.sqlite`.
3. Péguelo en una memoria USB, en otra carpeta segura o en cualquier lugar que considere adecuado.
4. Si quiere conservar también las copias automáticas, copie la carpeta entera `copias\`.

## 8. Cómo llevar los datos a otra computadora

Si cambia de computadora o quiere usar SAFIPUV en otra máquina:

1. En la computadora vieja, abra `%LOCALAPPDATA%\SAFIPUV\` y copie la carpeta entera (`datos.sqlite`, `registro.log` y `copias\`).
2. Lleve esa carpeta en una memoria USB o por el medio que use habitualmente.
3. En la computadora nueva, guarde `safipuv.exe` donde prefiera (ver sección 2).
4. Pegue la carpeta `SAFIPUV` dentro de `%LOCALAPPDATA%` de la computadora nueva (si ya existe una, reemplácela).
5. Abra `safipuv.exe` en la computadora nueva y verá toda su información tal como la dejó.

## 9. Cómo cerrar el programa ("Salir de SAFIPUV")

Para cerrar el programa correctamente, no use la X de la ventana del navegador ni apague la computadora de golpe.

1. Dentro del programa, haga clic en el botón **Salir de SAFIPUV**.
2. El programa se apaga en orden y guarda toda su información correctamente.
3. La próxima vez que haga doble clic en `safipuv.exe`, reabre lo que ya tenía.

## 10. Qué hacer si no abre (registro.log)

Si el programa no abre o algo no funciona como esperado:

1. Abra la carpeta `%LOCALAPPDATA%\SAFIPUV\` (Windows + R, escriba la ruta y presione Enter).
2. Busque el archivo `registro.log` y ábralo con el Bloc de notas.
3. Revise las últimas líneas del archivo: ahí se explica qué ocurrió.
4. Si la puerta de entrada del programa (el puerto 8765) estaba ocupada, el programa eligió otra libre automáticamente; eso queda anotado en el registro.
5. Si no puede resolverlo, anote lo que dice el registro y consulte con quien le entregó o instaló el programa.

## 11. Cómo verificar la versión

Para saber qué versión del programa está usando:

1. Abra el Símbolo del sistema (terminal de Windows).
2. Vaya a la carpeta donde guardó `safipuv.exe`.
3. Escriba el siguiente comando y presione Enter:
   ```
   safipuv.exe version
   ```
4. La versión también se muestra al final de cada pantalla del programa, en el pie de página.

## 12. Firmado del ejecutable (pendiente)

El ejecutable de SAFIPUV todavía no tiene una firma digital de una empresa reconocida. Ese es el motivo por el cual Windows muestra el aviso de SmartScreen que se explica en la sección 5.

Cuando el ejecutable esté firmado, ese aviso dejará de aparecer automáticamente.

Mientras tanto, puede seguir verificando que el archivo es auténtico comparando su huella digital (SHA256) con la de `SHA256SUMS.txt`, como se indica en la sección 5.

## Actualizar el programa (para el tesorero)

1. Abra SAFIPUV y entre a **Actualizaciones** (en el tablero de inicio).
2. Pulse **Buscar actualización**. El programa consulta GitHub; es la única vez que se conecta a internet, y solo si usted lo pide.
3. Si hay una versión nueva, aparece con sus novedades. Pulse **Instalar ahora**.
4. El programa guarda una copia de seguridad de sus datos, descarga la versión, comprueba su firma de seguridad, se cierra y se vuelve a abrir solo con la versión nueva. Sus datos, sus copias y sus datos de tesorero no se tocan.

Si la comprobación de seguridad falla, no se instala nada y el programa sigue como estaba.

## Publicar una versión (para el dueño)

1. `make windows`: compila y numera la versión (`safipuv-NNN`).
2. `NOTAS="Qué cambió" make release`: firma las huellas, comprueba la firma, sube el código y crea la Release en GitHub.

La **llave de firma** está en `~/.safipuv-signing/release.key` (fuera del proyecto, permiso solo para el dueño). Quien la tenga puede publicar versiones que los programas aceptarán: guárdela como una contraseña y haga una copia en un lugar seguro. **Si se pierde, los programas ya instalados no podrán actualizarse solos** y habrá que reinstalarlos a mano. Nunca la suba a GitHub ni la comparta. La llave pública va dentro del programa (`internal/update/publickey.txt`).
