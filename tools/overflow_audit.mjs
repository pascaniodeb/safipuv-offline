#!/usr/bin/env node
// Audita el borde real de todos los elementos visibles. No usa document.scrollWidth:
// overflow-x: clip puede ocultar un elemento sin cambiar ese valor.

import process from 'node:process';
import {createRequire} from 'node:module';

const [url, code] = process.argv.slice(2);
if (!url || !code) {
  console.error('Uso: node tools/overflow_audit.mjs URL CÓDIGO');
  process.exit(2);
}

let puppeteer;
try {
  puppeteer = createRequire(import.meta.url)('puppeteer');
} catch {
  try {
    puppeteer = createRequire(import.meta.url)('puppeteer-core');
  } catch (coreError) {
    console.error('No se pudo cargar Puppeteer ni puppeteer-core. Instale Puppeteer globalmente o indique NODE_PATH:', coreError.message);
    process.exit(2);
  }
}

const executablePath = process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
const browser = await puppeteer.launch({headless: true, executablePath});
const page = await browser.newPage();
const widths = [360, 390, 768, 1024, 1280, 1920];
const routes = new Set(['/','/importar','/cadena','/panel','/pastores','/deduccion-especial','/identidad','/fondos','/unica','/copias','/actualizaciones','/salir','/salir/hecho']);
const failures = [];

// Las descargas de Excel no son pantallas: se excluyen de la auditoría visual.
const screenPath = href =>
  !href.endsWith('/excel') &&
  (href === '/' || ['/meses','/fondos','/unica','/importar','/cadena','/panel','/pastores','/deduccion-especial','/identidad','/copias','/actualizaciones','/salir'].some(base => href.startsWith(base)));

const visit = async route => {
  const response = await page.goto(new URL(route, url).href, {waitUntil: 'domcontentloaded'});
  await page.waitForNetworkIdle({idleTime: 100, timeout: 5000}).catch(() => {});
  const pathname = new URL(page.url()).pathname;
  if (!response || response.status() < 200 || response.status() >= 300 || pathname !== route) {
    throw new Error(`Ruta no auditada: se esperaba ${route}, se obtuvo ${pathname} (${response?.status() ?? 'sin respuesta'})`);
  }
};

const initial = await page.goto(`${url}/?codigo=${encodeURIComponent(code)}`, {waitUntil: 'domcontentloaded'});
await page.waitForNetworkIdle({idleTime: 100, timeout: 5000}).catch(() => {});
if (!initial || initial.status() < 200 || initial.status() >= 300 || new URL(page.url()).pathname !== '/') {
  throw new Error(`No se pudo abrir la sesión: ${initial?.status() ?? 'sin respuesta'} ${page.url()}`);
}
for (const href of await page.$$eval('a[href]', links => links.map(link => new URL(link.href).pathname))) {
  if (/^\/meses\/\d{4}-\d{2}$/.test(href)) {
    routes.add(href);
    routes.add(`${href}/contabilidad`);
    routes.add(`${href}/asientos`);
    routes.add(`${href}/envios`);
    routes.add(`${href}/matriz`);
    routes.add(`${href}/cierre`);
  }
}

// Los detalles de los fondos se anuncian en /fondos: se recorren igual que los meses.
await page.goto(new URL('/fondos', url).href, {waitUntil: 'domcontentloaded'});
await page.waitForNetworkIdle({idleTime: 100, timeout: 5000}).catch(() => {});
for (const href of await page.$$eval('a[href]', links => links.map(link => new URL(link.href).pathname))) {
  if (/^\/fondos\/[a-z_]+$/.test(href)) routes.add(href);
}

for (const route of [...routes]) {
  if (!screenPath(route)) routes.delete(route);
}

for (const route of routes) {
  for (const width of widths) {
    await page.setViewport({width, height: 900, deviceScaleFactor: 1});
    await visit(route);
    const items = await page.evaluate(() => {
      const viewport = window.innerWidth;
      const visible = element => {
        const style = getComputedStyle(element);
        const rect = element.getBoundingClientRect();
        return style.display !== 'none' && style.visibility !== 'hidden' && style.opacity !== '0' &&
          !element.hidden && rect.width > 0 && rect.height > 0;
      };
      const ignored = element => {
        const head = element.closest('thead');
        return head && getComputedStyle(head).position === 'absolute';
      };
      return [...document.querySelectorAll('body *')].filter(element => visible(element) && !ignored(element)).flatMap(element => {
        const rect = element.getBoundingClientRect();
        const edgeOverflow = rect.right > viewport + 0.5 || rect.left < -0.5;
        const contentOverflow = element !== document.body && element !== document.documentElement &&
          element.scrollWidth > element.clientWidth + 0.5 &&
          !['hidden', 'clip'].includes(getComputedStyle(element).overflowX);
        if (!edgeOverflow && !contentOverflow) return [];
        return [{
          tag: element.tagName.toLowerCase(), id: element.id, className: String(element.className || '').slice(0, 120),
          left: Math.round(rect.left * 100) / 100, right: Math.round(rect.right * 100) / 100,
          elementWidth: Math.round(rect.width * 100) / 100, text: (element.innerText || '').trim().replace(/\s+/g, ' ').slice(0, 100),
          kind: edgeOverflow ? 'borde' : 'contenido',
        }];
      });
    });
    for (const item of items) failures.push({route, viewport: width, ...item});
  }
}

await browser.close();
if (failures.length) {
  console.log(`con desborde: ${failures.length}`);
  for (const failure of failures) console.log(JSON.stringify(failure));
  process.exit(1);
}
console.log('con desborde: 0');
