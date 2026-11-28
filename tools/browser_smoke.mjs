// Prueba con navegador real de los formularios POST (bienvenida y salir). Las pruebas de Go simulan el navegador y no
// detectaron que Chrome y Edge mandan «Origin: null» con la política de referrer anterior.
// Uso: go run ./tools/sampledb -out /tmp/vacia.sqlite -empty
//      safipuv-offline serve -db /tmp/vacia.sqlite -port 8801 -no-browser
//      NODE_PATH=$(npm root -g) node tools/browser_smoke.mjs http://127.0.0.1:8801 CODIGO
import { createRequire } from 'module';
const require = createRequire(import.meta.url);
const puppeteer = require('puppeteer-core');
const [,, base, code] = process.argv;
const browser = await puppeteer.launch({ executablePath: '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', headless: 'new' });
const page = await browser.newPage();
await page.goto(`${base}/?codigo=${code}`, { waitUntil: 'networkidle2' });
console.log('1. tras entrar:', new URL(page.url()).pathname);
await page.select('#region', 'capital');
await page.select('#distrito', 'capital_centro');
await page.select('#sector', 'capital_centro_1');
await page.type('#nombres', 'Ana María');
await page.type('#apellidos', 'Pérez');
await page.type('#cedula', '12345678');
await Promise.all([page.waitForNavigation({ waitUntil: 'networkidle2' }), page.click('button[type=submit]')]);
let text = await page.evaluate(() => document.body.innerText);
console.log('2. guardar identidad:', text.includes('Petición rechazada') ? 'RECHAZADO' : 'OK en ' + new URL(page.url()).pathname);
await page.goto(`${base}/salir`, { waitUntil: 'networkidle2' });
await Promise.all([page.waitForNavigation({ waitUntil: 'networkidle2' }), page.click('form button[type=submit]')]);
text = await page.evaluate(() => document.body.innerText);
console.log('3. salir:', text.includes('Petición rechazada') ? 'RECHAZADO' : 'OK: ' + text.slice(0, 80).replace(/\n/g, ' '));
await browser.close();
