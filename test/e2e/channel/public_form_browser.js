const {spawn} = require("node:child_process");
const {readFileSync, readdirSync} = require("node:fs");
const {setTimeout: pause} = require("node:timers/promises");

const {link, pin, fields} = JSON.parse(readFileSync(0, "utf8"));
const installed = readdirSync("/ms-playwright").find(name => name.startsWith("chromium_headless_shell-"));
const shell = "/ms-playwright/" + installed + "/chrome-headless-shell-linux64/chrome-headless-shell";
const chrome = spawn(shell, [
  "--no-sandbox", "--disable-background-networking", "--disable-dev-shm-usage",
  "--remote-debugging-pipe", "--ignore-certificate-errors-spki-list=" + pin, "about:blank"
], {stdio: ["ignore", "ignore", "ignore", "pipe", "pipe"]});
const pending = new Map();
let buffer = "";
let next = 1;
chrome.stdio[4].setEncoding("utf8").on("data", chunk => {
  const messages = (buffer + chunk).split("\0");
  buffer = messages.pop();
  for (const line of messages) {
    const message = JSON.parse(line);
    const receiver = pending.get(message.id);
    if (!receiver) continue;
    pending.delete(message.id);
    if (message.error) receiver.reject(new Error("Chromium command failed"));
    else receiver.resolve(message.result);
  }
});

function send(method, params = {}, sessionId) {
  const id = next++;
  chrome.stdio[3].write(JSON.stringify({id, method, params, sessionId}) + "\0");
  return new Promise((resolve, reject) => pending.set(id, {resolve, reject}));
}

async function waitFor(evaluate, expression, stage) {
  for (let tries = 0; tries < 100; tries++) {
    if (await evaluate(expression)) return;
    await pause(80);
  }
  throw new Error(stage);
}

async function run() {
  const {targetId} = await send("Target.createTarget", {url: "about:blank"});
  const {sessionId} = await send("Target.attachToTarget", {targetId, flatten: true});
  const evaluate = async expression => {
    const reply = await send("Runtime.evaluate", {expression, returnByValue: true}, sessionId);
    if (reply.exceptionDetails) throw new Error("browser DOM action raised an exception");
    return reply.result.value;
  };
  await send("Page.navigate", {url: link}, sessionId);
  await waitFor(evaluate, "window.isSecureContext && !!document.querySelector('#pair-code')", "public HTTPS form did not load");
  await evaluate(`document.querySelector("#pair button").click()`);
  await waitFor(evaluate, "!document.querySelector('#pair-comparison').hidden", "browser did not show its comparison");
  if (!await evaluate("document.querySelector('#credential').hidden && !document.querySelector('#fields').childElementCount")) {
    throw new Error("browser opened the credential fields before private chat confirmation");
  }
  console.log(await evaluate("document.querySelector('#pair-code').textContent"));
  await waitFor(evaluate, "!document.querySelector('#credential').hidden", "paired schema did not open");
  await send("Page.reload", {}, sessionId);
  await waitFor(evaluate, "document.querySelector('#credential') && !document.querySelector('#credential').hidden",
    "paired form did not reopen in the same browser");
  await refuseUnpairedBrowser();
  await evaluate(`for (const [name, value] of Object.entries(${JSON.stringify(fields)})) {
    document.getElementById("credential-" + name).value = value;
  }
  document.querySelector("#submit").click()`);
  await waitFor(evaluate, "document.querySelector('#credential').hidden && document.querySelector('[role=status]').textContent !== ''",
    "browser credential submission was not accepted");
}

async function refuseUnpairedBrowser() {
  const {browserContextId} = await send("Target.createBrowserContext");
  const {targetId} = await send("Target.createTarget", {url: "about:blank", browserContextId});
  const {sessionId} = await send("Target.attachToTarget", {targetId, flatten: true});
  const evaluate = async expression => {
    const reply = await send("Runtime.evaluate", {expression, returnByValue: true, awaitPromise: true}, sessionId);
    if (reply.exceptionDetails) throw new Error("credential status probe raised an exception");
    return reply.result.value;
  };
  try {
    await send("Page.navigate", {url: link}, sessionId);
    await waitFor(evaluate, "!!document.querySelector('#pair-code')", "unpaired browser did not receive the confirmation page");
    const status = await evaluate(`fetch(location.pathname + "/status", {cache: "no-store"}).then(response => response.status)`);
    if (status !== 403) throw new Error("a different browser read the paired credential status");
  } finally {
    await send("Target.disposeBrowserContext", {browserContextId});
  }
}

const guard = setTimeout(() => {
  console.error("browser proof timed out");
  chrome.kill();
  process.exit(1);
}, 30000);
run().catch(err => {
  console.error(err.message);
  process.exitCode = 1;
}).finally(() => {
  clearTimeout(guard);
  chrome.kill();
});
