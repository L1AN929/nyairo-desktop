// Run through TestV05LanRealChromeSecurity, which supplies isolated endpoints and credentials on stdin.
import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import {readFile} from 'node:fs/promises';
import path from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';

let input = '';
for await (const chunk of process.stdin) input += chunk;
const config = JSON.parse(input);
const chrome = spawn(config.chromePath, [
  '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
  '--disable-background-networking', '--disable-component-update', '--disable-sync',
  '--disable-extensions', '--remote-debugging-address=127.0.0.1', '--remote-debugging-port=0',
  `--user-data-dir=${config.profilePath}`, `--ignore-certificate-errors-spki-list=${config.spki}`,
  'about:blank'
], {stdio: 'ignore', windowsHide: true});
let spawnError;
chrome.on('error', error => { spawnError = error; });

let socket;
let sequence = 0;
const pending = new Map();
const events = [];
function send(method, params = {}) {
  const id = ++sequence;
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      pending.delete(id);
      reject(new Error(`CDP timed out for ${method}`));
    }, 10000);
    pending.set(id, {resolve, reject, timer});
    socket.send(JSON.stringify({id, method, params}));
  });
}
async function evaluate(expression) {
  const result = await send('Runtime.evaluate', {expression, awaitPromise: true, returnByValue: true});
  if (result.exceptionDetails) throw new Error(result.exceptionDetails.text);
  return result.result.value;
}
async function until(check, description) {
  const deadline = Date.now() + 10000;
  while (Date.now() < deadline) {
    const result = await check();
    if (result) return result;
    await delay(50);
  }
  throw new Error(`Timed out waiting for ${description}`);
}
async function navigate(url, condition) {
  await send('Page.navigate', {url});
  await until(() => evaluate(`location.href === ${JSON.stringify(url)} && (${condition})`).catch(() => false), url);
}
async function control(action) {
  const response = await fetch(config.controlURL, {
    method: 'POST', headers: {'Content-Type': 'application/json', 'X-Nyairo-CSRF': config.controlCSRF},
    body: JSON.stringify(action)
  });
  assert.equal(response.status, 200);
  return response.json();
}

try {
  const debuggingPort = await until(async () => {
    if (spawnError) throw spawnError;
    if (chrome.exitCode !== null) throw new Error(`Chrome exited with ${chrome.exitCode}`);
    try {
      return (await readFile(path.join(config.profilePath, 'DevToolsActivePort'), 'utf8')).split('\n')[0];
    } catch { return false; }
  }, 'isolated Chrome debugger');
  const pages = await (await fetch(`http://127.0.0.1:${debuggingPort}/json/list`)).json();
  socket = new WebSocket(pages.find(page => page.type === 'page').webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    socket.addEventListener('open', resolve, {once: true});
    socket.addEventListener('error', reject, {once: true});
  });
  socket.addEventListener('message', event => {
    const message = JSON.parse(event.data);
    if (message.id) {
      const callback = pending.get(message.id);
      if (!callback) return;
      pending.delete(message.id);
      clearTimeout(callback.timer);
      if (message.error) callback.reject(new Error(message.error.message));
      else callback.resolve(message.result);
    } else {
      events.push(message);
    }
  });
  await send('Page.enable');
  await send('Runtime.enable');
  await send('Network.enable');
  await send('Emulation.setDeviceMetricsOverride', {width: 390, height: 844, deviceScaleFactor: 1, mobile: true});
  await navigate(config.mobileURL, "document.getElementById('pairingForm') !== null");
  assert.equal(await evaluate("document.getElementById('pairingStatus').getAttribute('role')"), 'status');
  await evaluate(`document.getElementById('pairingCode').value = ${JSON.stringify(config.pairingCode)}; document.getElementById('pairingSubmit').click(); true`);
  await until(() => evaluate("!!document.getElementById('glanceText') && document.getElementById('glanceText').textContent.includes('浏览器测试小屋')").catch(() => false), 'paired page and real glance');
  const cookies = (await send('Network.getCookies', {urls: [config.mobileURL]})).cookies;
  const session = cookies.find(cookie => cookie.name === 'nyairo_lan_session');
  assert.ok(session, 'browser must store the issued session cookie');
  assert.equal(session.secure, true);
  assert.equal(session.httpOnly, true);
  assert.equal(session.sameSite, 'Strict');
  assert.ok(session.expires > Date.now() / 1000 + 23 * 3600 && session.expires < Date.now() / 1000 + 25 * 3600);
  assert.equal(await evaluate("document.cookie.includes('nyairo_lan_session')"), false, 'page JavaScript must not read HttpOnly cookie');
  const glance = await evaluate("fetch('/mobile/api/glance').then(async response => ({status:response.status, body:await response.json()}))");
  assert.equal(glance.status, 200);
  assert.equal(glance.body.connected, true);
  assert.equal(glance.body.living_town.ta_presence.location_name_cn, '浏览器测试小屋');
  await evaluate("Array.from(document.querySelectorAll('button')).find(button => button.textContent === '我回屋了').click(); true");
  await until(() => evaluate("document.getElementById('msgTip').textContent === '已经同步回屋里了。'"), 'actual permitted action button');
  console.log('PASS actual HTTPS pairing form, Secure/HttpOnly/Strict 24h browser cookie, authenticated glance and permitted action button');

  await navigate(config.attackURL + '/', "document.getElementById('attack') !== null");
  const eventStart = events.length;
  await evaluate("document.getElementById('attack').click(); true");
  await until(() => evaluate('window.attackDone === true'), 'cross-port browser request');
  const actionURL = new URL('/mobile/api/action', config.mobileURL).href;
  const attackRequest = await until(() => events.slice(eventStart).find(event => event.method === 'Network.requestWillBeSent' && event.params.request.url === actionURL), 'cross-port CDP request');
  const attackID = attackRequest.params.requestId;
  const requestExtra = await until(() => events.slice(eventStart).find(event => event.method === 'Network.requestWillBeSentExtraInfo' && event.params.requestId === attackID), 'cross-port request headers');
  const responseExtra = await until(() => events.slice(eventStart).find(event => event.method === 'Network.responseReceivedExtraInfo' && event.params.requestId === attackID), 'cross-port response status');
  const headers = Object.fromEntries(Object.entries(requestExtra.params.headers).map(([key, value]) => [key.toLowerCase(), value]));
  assert.equal(headers.origin, config.attackURL);
  assert.equal(headers['sec-fetch-site'], 'same-site');
  assert.ok(headers.cookie?.includes('nyairo_lan_session='), 'same-site cross-port attack must carry session cookie');
  assert.equal(responseExtra.params.statusCode, 403, 'server must reject the browser cross-port write');
  console.log('PASS real HTTPS cross-port same-site POST carried session cookie and received HTTP 403');

  const status = await (await fetch(config.controlURL)).json();
  assert.equal(status.active_session_ids.length, 1);
  await control({action: 'revoke_device', session_id: status.active_session_ids[0]});
  await navigate(config.mobileURL, "document.getElementById('pairingForm') !== null");
  assert.equal(await evaluate("fetch('/mobile/api/glance').then(response => response.status)"), 401);
  assert.ok((await send('Network.getCookies', {urls: [config.mobileURL]})).cookies.some(cookie => cookie.name === 'nyairo_lan_session'), 'revoked cookie should remain in browser so server-side revocation is exercised');
  console.log('PASS real device revoke rejected retained browser cookie, returned pairing page and denied glance');
  console.log('BOUNDARY Chrome certificate exception is limited to the ephemeral SPKI in this isolated process. Phone CA trust and physical LAN remain unverified. Upstream world data is synthetic.');
} finally {
  if (socket?.readyState === WebSocket.OPEN) {
    try { await send('Browser.close'); } catch {}
    socket.close();
  }
  if (chrome.exitCode === null) {
    await Promise.race([new Promise(resolve => chrome.once('exit', resolve)), delay(3000)]);
    if (chrome.exitCode === null) chrome.kill();
  }
  for (const callback of pending.values()) clearTimeout(callback.timer);
}
