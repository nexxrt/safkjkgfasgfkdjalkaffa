import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import { spawn } from "node:child_process";
import { once } from "node:events";
import net from "node:net";
import { mkdtemp, rm } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { createDriverRequest } from "./webdriver-request.mjs";

const base = new URL(process.env.HC_TEST_URL);
assert.equal(base.protocol, "http:");
assert.equal(base.hostname, "127.0.0.1");
const setupToken = process.env.HC_TEST_SETUP_TOKEN;
assert.ok(setupToken, "test setup token required");
const listener = net.createServer();
listener.listen(0, "127.0.0.1");
await once(listener, "listening");
const port = listener.address().port;
await new Promise((resolve, reject) => listener.close(e => e ? reject(e) : resolve()));
// Keep the generated profile accessible to both driver and packaged Firefox.
const profileRoot = await mkdtemp(join(homedir(), "hypercord-browser-e2e-"));
const driver = spawn(process.env.GECKODRIVER || "geckodriver", [
  "--host", "127.0.0.1", "--port", String(port),
  "--websocket-port", "0", "--profile-root", profileRoot, "--log", "warn",
], {stdio:["ignore","pipe","pipe"], detached:process.platform !== "win32"});
const driverUrl = "http://127.0.0.1:" + port;
const runSignal = AbortSignal.timeout(150_000);
let session;
let spawnError;
let startupLog = "";
driver.on("error", err => { spawnError = err; });
for (const stream of [driver.stdout, driver.stderr]) {
  stream.on("data", chunk => {
    // Capture only startup diagnostics, before navigation or auth commands.
    if (!session) startupLog = (startupLog + chunk.toString()).slice(-2048);
  });
}
const exited = () => driver.exitCode !== null || driver.signalCode !== null;
const stop = signal => {
  if (!driver.pid) return;
  try {
    if (process.platform === "win32") driver.kill(signal);
    else process.kill(-driver.pid, signal);
  } catch (error) {
    if (error.code !== "ESRCH") throw error;
  }
};
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
async function wait(name, fn, timeout = 20000) {
  const end = Date.now() + timeout;
  do {
    const value = await fn();
    if (value) return value;
    await sleep(100);
  } while (Date.now() < end);
  throw new Error("Timed out: " + name);
}
const request = createDriverRequest(driverUrl, runSignal);
const command = (path, method, data, missing) => request("/session/" + session + path, method, data, missing);
async function find(selector) {
  return wait("element " + selector, async () => {
    const element = await command("/element", "POST", {using:"css selector",value:selector}, true);
    return element?.["element-6066-11e4-a52e-4f735466cecf"];
  });
}
async function click(selector) { await command("/element/" + await find(selector) + "/click", "POST", {}); }
async function type(selector, value) { await command("/element/" + await find(selector) + "/value", "POST", {text:value}); }
async function evaluate(script, args = []) { return command("/execute/sync", "POST", {script,args}); }
async function clickText(label) {
  const id = await wait("button " + label, async () => {
    const element = await command("/element", "POST", {using:"xpath",value:"//button[normalize-space(.)='"+label+"']"},true);
    return element?.["element-6066-11e4-a52e-4f735466cecf"];
  });
  await command("/element/" + id + "/click", "POST", {});
}
function totp(secret, offset = 0) {
  let bits=0, value=0; const bytes=[];
  for(const char of secret.toUpperCase().replace(/=+$/,"")) {
    const n="ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(char);
    assert.ok(n>=0,"invalid synthetic TOTP secret");
    value=(value<<5)|n; bits+=5;
    if(bits>=8){bytes.push((value >>> (bits-8)) & 255);bits-=8;}
  }
  const counter=Buffer.alloc(8);counter.writeBigUInt64BE(BigInt(Math.floor(Date.now()/30000) + offset));
  const digest=createHmac("sha1",Buffer.from(bytes)).update(counter).digest();
  return String((digest.readUInt32BE(digest.at(-1)&15)&0x7fffffff)%1000000).padStart(6,"0");
}
const api = (path, token) => fetch(new URL(path,base),{headers:token?{authorization:"Bearer "+token}:{},signal:AbortSignal.timeout(5000)});
const checks=[];
try {
  await wait("WebDriver startup",async()=>{
    if(spawnError || exited()) throw new Error("geckodriver failed to start");
    try{return (await request("/status"))?.ready === true;}catch{return false;}
  });
  console.log("WebDriver ready; creating Firefox session");
  const result=await request("/session","POST",{capabilities:{alwaysMatch:{browserName:"firefox","moz:firefoxOptions":{args:["-headless"]}}}});
  session=result.sessionId;assert.ok(session,"missing browser session");
  console.log("Firefox session ready");
  await command("/timeouts","POST",{script:10000,pageLoad:30000,implicit:0});
  await command("/window/rect","POST",{width:1440,height:1000});
  await command("/url","POST",{url:base.href});
  assert.equal((await api("/api/users/me/permissions")).status,401,"unauthenticated request must fail");
  checks.push("unauthenticated API denied");
  await clickText("Создать");
  await type('input[placeholder="Секретный токен первичной настройки"]',setupToken);
  await type('input[autocomplete="username"]',"browser-e2e");
  await click(".hc-auth-primary");
  const secret=await wait("TOTP enrollment",()=>evaluate("return document.querySelector('.hc-auth-body code')?.textContent?.trim() || null"));
  const codeSelector = 'input[autocomplete="one-time-code"]';
  const nearbyCodes = new Set([-2,-1,0,1,2].map(offset=>totp(secret,offset)));
  let invalidCode = 0;
  while(nearbyCodes.has(String(invalidCode).padStart(6,"0"))) invalidCode++;
  await type(codeSelector,String(invalidCode).padStart(6,"0"));
  await click(".hc-auth-primary");
  await wait("invalid TOTP rejected",()=>evaluate("return Boolean(document.querySelector('.hc-auth-error[role=alert]')?.textContent?.trim())"));
  assert.equal(await evaluate("return localStorage.getItem('hc_web_session') === null"),true,"invalid TOTP created session");
  checks.push("invalid TOTP denied without session");
  await command("/element/" + await find(codeSelector) + "/clear","POST",{});
  await type(codeSelector,totp(secret));
  await click(".hc-auth-primary");
  await find('[aria-label="Мой профиль"]');
  const token=await wait("authenticated session",()=>evaluate("return JSON.parse(localStorage.getItem('hc_web_session') || 'null')?.token || null"));
  assert.equal((await api("/api/users/me/permissions",token)).status,200,"authenticated API denied");
  checks.push("real setup and TOTP login");
  const text="browser-e2e-message";
  await find("#draft");
  await type("#draft",text);
  await click('button[aria-label="Отправить"]');
  await wait("message in history",()=>evaluate("return document.querySelector('#messages')?.innerText.includes(arguments[0]) || false",[text]));
  await wait("server persisted ciphertext",async()=>{
    const res=await api("/api/messages?channel_id=general",token);
    assert.equal(res.status,200,"history API failed");
    const {messages}=await res.json();
    return messages.length===1 && typeof messages[0].ciphertext==="string" && messages[0].ciphertext.length>0 && !JSON.stringify(messages).includes(text);
  });
  checks.push("message sent and stored as ciphertext");
  await command("/refresh","POST",{});
  await wait("decrypted history after reload",()=>evaluate("return document.querySelector('#messages')?.innerText.includes(arguments[0]) || false",[text]));
  checks.push("reload restores history");
  await click('[aria-label="Мой профиль"]');
  await clickText("Выйти");
  await find(".hc-auth-card");
  await wait("revoked session",async()=>(await api("/api/users/me/permissions",token)).status===401);
  assert.equal(await evaluate("return localStorage.getItem('hc_web_session') === null"),true,"session persistence not cleared");
  await command("/refresh","POST",{});
  await find(".hc-auth-card");
  assert.equal(await evaluate("return Boolean(document.querySelector('#messages'))"),false,"authenticated workspace after logout");
  checks.push("logout revokes session and survives reload");
  console.log(JSON.stringify({browser:"Firefox",checks,ok:true}));
} catch (error) {
  if (!session && startupLog.trim()) console.error("Driver startup diagnostics:\n" + startupLog.trim());
  throw error;
} finally {
  try {
    if(session) await request("/session/"+session,"DELETE",undefined,false,true).catch(()=>{});
    stop("SIGTERM");
    if (!exited() && driver.pid) await Promise.race([once(driver,"exit"),sleep(3000)]);
    // The session creation response may have been lost. Terminate any
    // remaining members of our dedicated process group, not other browsers.
    if (process.platform !== "win32" || !exited()) stop("SIGKILL");
    if (!exited() && driver.pid) await Promise.race([once(driver,"exit"),sleep(3000)]);
  } finally {
    await rm(profileRoot,{recursive:true,force:true});
  }
}
