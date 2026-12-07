const pair = document.querySelector("#pair");
const comparison = document.querySelector("#pair-comparison");
const form = document.querySelector("#credential");
const submit = document.querySelector("#submit");
const fields = document.querySelector("#fields");
const account = document.querySelector("#account");
const statusText = document.querySelector("[role=status]");
const provider = document.querySelector("#provider");
const device = document.querySelector("#device");
const cancel = document.querySelector("#cancel");
const retryLaunch = document.querySelector("#retry-launch");
const loginMode = document.querySelector("#login-mode");
let ticket = config.loopback ? location.hash.slice(1) : "";
let view;
let pollTimer;
let statusGeneration = 0;
if (location.hash) history.replaceState(null, "", location.pathname + location.search);

const callForm = (path, proof) => fetch(location.pathname + path, {
  method: "POST", headers: {"Content-Type": "application/json", "X-HHub-CSRF": view?.CSRF || ""},
  body: JSON.stringify({BrowserTicket: ticket, Revision: view?.Snapshot.Revision || 0, ...proof}), redirect: "error", cache: "no-store"
});

function renderFields(definition) {
  fields.replaceChildren();
  const declared = new Map((definition.Fields || []).map(field => [field.id, field]));
  const groups = definition.Screens?.flatMap(screen => screen.groups || []) ||
    definition.Groups || [Array.from(declared.keys())];
  for (const group of groups) {
    const block = document.createElement("div");
    for (const id of group) {
      const field = declared.get(id);
      const label = document.createElement("label");
      const input = document.createElement(field.kind === "json" ? "textarea" : "input");
      input.id = "credential-" + id;
      input.name = id;
      if (field.kind === "json") {
        input.spellcheck = false;
        input.setAttribute("autocorrect", "off");
        input.autocapitalize = "none";
      } else {
        input.type = field.kind === "bytes" ? "file" : field.sensitive ? "password" : "text";
      }
      input.required = id === definition.Snapshot.Needed || (field.mode ? field.mode !== "optional" : field.required);
      input.maxLength = field.max;
      input.autocomplete = "off";
      label.htmlFor = input.id;
      label.textContent = definition.Labels[id];
      block.append(label, input);
      const description = definition.Help?.[id];
      if (description) {
        const help = document.createElement("small");
        help.id = input.id + "-help";
        help.textContent = description;
        input.setAttribute("aria-describedby", help.id);
        block.append(help);
      }
      if (definition.Snapshot.Received?.includes(id)) addRetained(block, input);
      else if (id !== definition.Snapshot.Needed && field.mode === "probe") block.append(skipControl(id, input));
    }
    fields.append(block);
  }
}

function addRetained(block, input) {
  input.hidden = input.disabled = true;
  const value = document.createElement("span");
  value.textContent = config.retained;
  const replace = document.createElement("button");
  replace.type = "button";
  replace.textContent = config.replace;
  replace.addEventListener("click", () => {
    input.hidden = input.disabled = false;
    input.focus();
    replace.remove();
    value.remove();
  });
  block.append(value, replace);
}

function skipControl(id, input) {
  const label = document.createElement("label");
  const skip = document.createElement("input");
  skip.type = "checkbox";
  skip.id = "skip-" + id;
  skip.addEventListener("change", () => {
    if (skip.checked) input.value = "";
    input.disabled = skip.checked;
    input.required = !skip.checked;
  });
  label.append(skip, document.createTextNode(config.skip));
  return label;
}

async function loadAccounts() {
  const response = await callForm("/accounts");
  if (!response.ok) return;
  const out = await response.json();
  account.options.length = 1;
  for (const choice of out.Accounts || []) account.add(new Option(choice.Label, choice.Ref));
  document.querySelector("#accounts").hidden = account.options.length <= 1;
}

async function openForm() {
  try {
    const response = await callForm("/view?lang=" + encodeURIComponent(config.language));
    if (!response.ok) throw new Error();
    if (!config.loopback) ticket = "";
    await applySnapshot(await response.json());
  } catch {
    statusText.textContent = config.refused;
  }
}

async function applySnapshot(current) {
  view = current;
  if (pair) {
    pair.reset();
    pair.hidden = true;
  }
  const state = current.Snapshot.State;
  if (comparison) {
    comparison.hidden = state !== "pairing";
    document.querySelector("#pair-code").textContent = current.PairingCode || "";
  }
  if (state === "pairing") {
    statusText.textContent = "";
    scheduleStatus();
    return;
  }
  showApprovedDetails(current);
  renderRecipientConfirmation(state === "open" && Boolean(current.Recipient?.Confirm));
  const actions = current.Snapshot.Actions || [];
  const activation = current.Snapshot.Activation;
  const retryIntake = actions.includes("retry-intake");
  retryLaunch.hidden = !retryIntake && !actions.includes("retry-launch");
  retryLaunch.textContent = retryIntake ?
    (current.Snapshot.Reason === "oauth-uncertain" ? config.retryLogin : config.retryCheck) : config.retryLaunch;
  cancel.hidden = !actions.includes("cancel");
  document.querySelector("#resume").hidden = state !== "pending" && !(state === "ready" && activation === "pending");
  if (state !== "open") {
    showDevice(null);
    provider.hidden = true;
    form.reset();
    form.hidden = true;
    fields.replaceChildren();
    statusText.textContent = current.Reason || (state === "pending" ? config.received :
      state === "ready" ? config.verified : config.refused);
    if (activation === "live") statusText.textContent = config.connected;
    if (activation === "launch-failed") statusText.textContent = config.launchFailed;
    if (state === "pending" || state === "ready" && activation === "pending") scheduleStatus();
    return;
  }
  if (current.OAuth) {
    applyOAuthSnapshot(current);
    return;
  }
  statusText.textContent = current.Reason || "";
  form.hidden = false;
  submit.disabled = !actions.includes("submit");
  renderFields(current);
  document.querySelector("#accounts").hidden = true;
  if (!current.Snapshot.Needed) await loadAccounts();
}

function renderRecipientConfirmation(required) {
  document.querySelector("#confirm-recipient")?.remove();
  const warning = document.querySelector("#recipient-confirmation");
  warning.hidden = !required;
  if (!required) return;
  const input = document.createElement("input");
  input.id = "confirm-recipient";
  input.type = "checkbox";
  input.required = true;
  input.setAttribute("aria-describedby", "recipient-warning");
  warning.querySelector("label").prepend(input);
}

function showApprovedDetails(current) {
  document.querySelector("#approved-details").hidden = false;
  document.querySelector("#destination").textContent = current.Recipient?.Authority || current.Destination;
  document.querySelector("#operation").textContent = current.Operation;
  const rights = current.Rights?.join(", ") || "";
  const accountLabel = current.AccountLabel || "";
  const deadline = current.Snapshot.ExpiresAt ? new Date(current.Snapshot.ExpiresAt * 1000).toLocaleString(config.language) : "";
  for (const [id, title, text] of [["provider-name", "provider-name-title", current.Recipient?.Provider || ""],
    ["rights", "rights-title", rights], ["verified-account", "account-title", accountLabel], ["deadline", "deadline-title", deadline]]) {
    const field = document.getElementById(id);
    field.textContent = text;
    field.hidden = document.getElementById(title).hidden = text === "";
  }
}

function applyOAuthSnapshot(current) {
  const snapshot = current.Snapshot;
  document.querySelector("#auth-method").hidden = !current.DeviceAvailable;
  form.hidden = false;
  showDevice(snapshot.Device, current.QR);
  const expired = snapshot.Reason === "device-expired";
  const waiting = ["waiting", "polling", "registering", "exchanging"].includes(snapshot.Reason) && !expired;
  loginMode.disabled = waiting;
  if (expired) loginMode.value = "device";
  submit.textContent = expired ? config.newCode : config.oauth;
  submit.hidden = Boolean(snapshot.Device) || snapshot.Reason === "uncertain";
  submit.disabled = !snapshot.Actions?.includes(loginMode.value);
  statusText.textContent = snapshot.Reason === "uncertain" ? config.uncertain : waiting ? config.waiting : "";
  if (waiting) scheduleStatus();
}

function showDevice(prompt, qr) {
  if (prompt && (!approvedDeviceURL(prompt.VerificationURI, prompt.VerificationHost) ||
      (prompt.VerificationURIComplete && !approvedDeviceURL(prompt.VerificationURIComplete, prompt.VerificationHost)))) {
    prompt = undefined;
  }
  device.hidden = !prompt;
  const images = document.querySelector("#device-qr");
  if (!prompt) {
    images.replaceChildren();
    document.querySelector("#device-code").textContent = "";
    document.querySelector("#device-url").removeAttribute("href");
    return;
  }
  const link = document.querySelector("#device-url");
  link.href = approvedDeviceURL(prompt.VerificationURI, prompt.VerificationHost);
  link.textContent = prompt.VerificationURI;
  document.querySelector("#device-code").textContent = prompt.UserCode;
  const seconds = Math.max(0, prompt.ExpiresAt - Math.floor(Date.now() / 1000));
  document.querySelector("#device-time").textContent =
    Math.floor(seconds / 60) + ":" + String(seconds % 60).padStart(2, "0");
  const source = qr ? "data:image/png;base64," + qr : "";
  if (!qr) images.replaceChildren();
  else if (images.firstChild?.src !== source) {
    const img = new Image(256, 256);
    img.alt = "QR";
    img.addEventListener("error", () => img.remove(), {once: true});
    img.src = source;
    images.replaceChildren(img);
  }
}

function approvedDeviceURL(raw, host) {
  try {
    const url = new URL(raw);
    const expected = new URL("https://" + host);
    if (url.protocol === "https:" && url.host === expected.host && !url.username && !url.password && !url.hash) {
      return url.href;
    }
  } catch {
    return undefined;
  }
}

function scheduleStatus() {
  clearTimeout(pollTimer);
  pollTimer = setTimeout(() => void refreshStatus(true), view?.Snapshot.PollAfterMS || 1500);
}

async function refreshStatus(retry) {
  const generation = ++statusGeneration;
  const lang = "?lang=" + encodeURIComponent(config.language);
  try {
    const response = config.loopback ? await callForm("/status" + lang) :
      await fetch(location.pathname + "/status" + lang, {cache: "no-store", redirect: "error"});
    if (response.status === 403) {
      if (view && generation === statusGeneration) {
        view = undefined;
        if (comparison) comparison.hidden = true;
        form.reset();
        form.hidden = true;
        fields.replaceChildren();
        statusText.textContent = config.refused;
      }
      return;
    }
    if (!response.ok) throw new Error();
    const snapshot = await response.json();
    if (generation === statusGeneration) await applySnapshot(snapshot);
  } catch {
    if (retry && generation === statusGeneration) {
      statusText.textContent = config.unavailable;
      scheduleStatus();
    }
  }
}

pair?.addEventListener("submit", async (event) => {
  event.preventDefault();
  const button = pair.querySelector("button");
  button.disabled = true;
  await openForm();
  button.disabled = false;
});

account.addEventListener("change", () => {
  fields.hidden = account.value !== "";
  fields.querySelectorAll("input,textarea").forEach(input => {
    input.disabled = fields.hidden || Boolean(document.getElementById("skip-" + input.name)?.checked);
  });
});

loginMode.addEventListener("change", () => { submit.disabled = !view.Snapshot.Actions?.includes(loginMode.value); });

async function credentialPayload() {
  const confirmed = document.querySelector("#confirm-recipient")?.checked === true;
  const requiresConfirmation = Boolean(view.Recipient?.Confirm);
  if (requiresConfirmation && !confirmed) throw new Error();
  if (account.value) return {AccountRef: account.value, ConfirmRecipient: confirmed};
  const values = Object.create(null);
  const skipped = [];
  for (const field of view.Fields) {
    if (document.getElementById("skip-" + field.id)?.checked) {
      skipped.push(field.id);
      continue;
    }
    const input = document.getElementById("credential-" + field.id);
    if (input.disabled) continue;
    const file = input.files?.[0];
    if (file && file.size > field.max) throw new Error();
    const value = file ? to64(new Uint8Array(await file.arrayBuffer())) : input.value;
    if (!file && value && new TextEncoder().encode(value).length > field.max) throw new Error();
    if (value || input.required) values[field.id] = value;
  }
  const envelope = requiresConfirmation || view.Fields.some(field => field.mode === "probe");
  const payload = envelope ? {Values: values, Skipped: skipped, ConfirmRecipient: confirmed} : values;
  return {Ciphertext: await sealFormFields(view, payload), ConfirmRecipient: confirmed};
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  submit.disabled = true;
  statusGeneration++;
  try {
    const action = view.OAuth ? loginMode.value : "submit";
    const response = await callForm("?action=" + action, view.OAuth ? null : await credentialPayload());
    if (!response.ok) throw new Error();
    if (view.OAuth) {
      const out = await response.json();
      if (out.AuthorizationURL) {
        provider.href = out.AuthorizationURL;
        provider.hidden = false;
        provider.focus();
      }
      await refreshStatus(true);
    } else {
      form.reset();
      fields.replaceChildren();
      form.hidden = true;
      statusText.textContent = config.received;
      scheduleStatus();
    }
  } catch {
    statusText.textContent = config.refused;
    submit.disabled = false;
  }
});

cancel.addEventListener("click", async () => {
  cancel.disabled = true;
  statusGeneration++;
  try {
    if (!(await callForm("?action=cancel")).ok) throw new Error();
    await refreshStatus(true);
  } catch {
    statusText.textContent = config.unavailable;
  } finally {
    cancel.disabled = false;
  }
});

retryLaunch.addEventListener("click", async () => {
  retryLaunch.disabled = true;
  statusGeneration++;
  try {
    const action = view.Snapshot.Actions.includes("retry-intake") ? "retry-intake" : "retry-launch";
    if (!(await callForm("?action=" + action, {ActivationRevision: view.Snapshot.Attempt?.Revision})).ok) throw new Error();
    await refreshStatus(true);
  } catch {
    statusText.textContent = config.unavailable;
  } finally {
    retryLaunch.disabled = false;
  }
});

document.querySelector("#copy-code").addEventListener("click", async () => {
  const code = document.querySelector("#device-code");
  try {
    await navigator.clipboard.writeText(code.textContent);
  } catch {
    const selection = getSelection();
    selection.selectAllChildren(code);
  }
});

if (ticket) void openForm();
else if (!config.loopback) void refreshStatus(false);
addEventListener("pageshow", event => {
  if (event.persisted) void refreshStatus(false);
});
