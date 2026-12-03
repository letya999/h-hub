const pair = document.querySelector("#pair");
const form = document.querySelector("#credential");
const submit = document.querySelector("#submit");
const fields = document.querySelector("#fields");
const account = document.querySelector("#account");
const statusText = document.querySelector("[role=status]");
let ticket = config.loopback ? location.hash.slice(1) : "";
let view;
if (location.hash) history.replaceState(null, "", location.pathname + location.search);

const callForm = (path, proof) => fetch(location.pathname + path, {
  method: "POST", headers: {"Content-Type": "application/json"},
  body: JSON.stringify({BrowserTicket: ticket, ...proof}), redirect: "error"
});

function renderFields(definition) {
  const declared = new Map((definition.Fields || []).map(field => [field.ID, field]));
  const groups = definition.Groups || [Array.from(declared.keys())];
  for (const group of groups) {
    const block = document.createElement("div");
    for (const id of group) {
      const field = declared.get(id);
      const label = document.createElement("label");
      const input = document.createElement(field.Kind === "json" ? "textarea" : "input");
      input.id = "credential-" + id;
      input.name = id;
      if (field.Kind !== "json") input.type = field.Kind === "bytes" ? "file" : field.Sensitive ? "password" : "text";
      input.required = field.Required;
      input.maxLength = field.Max;
      input.autocomplete = "off";
      label.htmlFor = input.id;
      label.textContent = definition.Labels[id];
      block.append(label, input);
    }
    fields.append(block);
  }
}

async function loadAccounts() {
  const response = await callForm("/accounts");
  if (!response.ok) return;
  const out = await response.json();
  for (const choice of out.Accounts || []) account.add(new Option(choice.Label, choice.Ref));
  document.querySelector("#accounts").hidden = account.options.length <= 1;
}

async function openForm() {
  try {
    const response = await callForm("/view?lang=" + encodeURIComponent(config.language));
    if (!response.ok) throw new Error();
    view = await response.json();
    document.querySelector("#destination").textContent = view.Destination;
    document.querySelector("#operation").textContent = view.Operation;
    renderFields(view);
    if (view.OAuth) submit.textContent = config.oauth;
    if (pair) {
      pair.reset();
      pair.hidden = true;
    }
    statusText.textContent = "";
    form.hidden = false;
    if (!view.OAuth) await loadAccounts();
  } catch {
    statusText.textContent = config.refused;
  }
}

pair?.addEventListener("submit", async (event) => {
  event.preventDefault();
  const button = pair.querySelector("button");
  button.disabled = true;
  ticket = document.querySelector("#pair-code").value.trim();
  await openForm();
  button.disabled = false;
});

account.addEventListener("change", () => {
  fields.hidden = account.value !== "";
  fields.querySelectorAll("input,textarea").forEach(input => { input.disabled = fields.hidden; });
});

async function credentialPayload() {
  if (account.value) return {AccountRef: account.value};
  const values = Object.create(null);
  for (const field of view.Fields) {
    const input = document.getElementById("credential-" + field.ID);
    const file = input.files?.[0];
    if (file && file.size > field.Max) throw new Error();
    const value = file ? to64(new Uint8Array(await file.arrayBuffer())) : input.value;
    if (value && value.length > field.Max) throw new Error();
    if (value || field.Required) values[field.ID] = value;
  }
  return {Ciphertext: await sealFormFields(view, values)};
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  submit.disabled = true;
  try {
    const response = view.OAuth ? await callForm("?flow=oauth") : await callForm("", await credentialPayload());
    if (!response.ok) throw new Error();
    if (view.OAuth) {
      location.assign((await response.json()).AuthorizationURL);
    } else {
      form.reset();
      form.hidden = true;
      ticket = "";
      statusText.textContent = config.success;
    }
  } catch {
    statusText.textContent = config.refused;
    submit.disabled = false;
  }
});

if (ticket) void openForm();
