const utf8 = (value) => new TextEncoder().encode(value);
const u16 = (value) => Uint8Array.of(value >> 8, value & 255);
const concat = (...parts) => {
  const data = new Uint8Array(parts.reduce((size, part) => size + part.length, 0));
  let offset = 0;
  for (const part of parts) {
    data.set(part, offset);
    offset += part.length;
  }
  return data;
};
const from64 = (value) => Uint8Array.from(atob(value), (c) => c.charCodeAt(0));
const to64 = (data) => {
  let value = "";
  for (const byte of data) value += String.fromCharCode(byte);
  return btoa(value);
};

async function hmac(key, data) {
  const secret = await crypto.subtle.importKey("raw", key, {name: "HMAC", hash: "SHA-256"}, false, ["sign"]);
  return new Uint8Array(await crypto.subtle.sign("HMAC", secret, data));
}

const labeledExtract = (suite, salt, label, ikm) =>
  hmac(salt.length ? salt : new Uint8Array(32), concat(utf8("HPKE-v1"), suite, utf8(label), ikm));

// All suite outputs fit within one SHA-256 HKDF expand block.
const labeledExpand = async (suite, key, label, info, length) =>
  (await hmac(key, concat(u16(length), utf8("HPKE-v1"), suite, utf8(label), info, Uint8Array.of(1)))).slice(0, length);

async function sealFormFields(view, fields) {
  const local = await crypto.subtle.generateKey({name: "ECDH", namedCurve: "P-256"}, false, ["deriveBits"]);
  return to64(await sealWithEphemeral(local, from64(view.PublicKey), utf8("h-hub credential form v1"),
    from64(view.Context), utf8(JSON.stringify(fields))));
}

async function sealWithEphemeral(local, recipient, info, aad, plaintext) {
  const ecdh = {name: "ECDH", namedCurve: "P-256"};
  const remote = await crypto.subtle.importKey("raw", recipient, ecdh, false, []);
  const enc = new Uint8Array(await crypto.subtle.exportKey("raw", local.publicKey));
  const dh = new Uint8Array(await crypto.subtle.deriveBits({name: "ECDH", public: remote}, local.privateKey, 256));
  const kem = concat(utf8("KEM"), u16(0x10));
  const prk = await labeledExtract(kem, new Uint8Array(), "eae_prk", dh);
  const shared = await labeledExpand(kem, prk, "shared_secret", concat(enc, recipient), 32);
  const suite = concat(utf8("HPKE"), u16(0x10), u16(1), u16(1));
  const pskHash = await labeledExtract(suite, new Uint8Array(), "psk_id_hash", new Uint8Array());
  const infoHash = await labeledExtract(suite, new Uint8Array(), "info_hash", info);
  const context = concat(Uint8Array.of(0), pskHash, infoHash);
  const secret = await labeledExtract(suite, shared, "secret", new Uint8Array());
  const keyBytes = await labeledExpand(suite, secret, "key", context, 16);
  const iv = await labeledExpand(suite, secret, "base_nonce", context, 12);
  const key = await crypto.subtle.importKey("raw", keyBytes, "AES-GCM", false, ["encrypt"]);
  const body = await crypto.subtle.encrypt({name: "AES-GCM", iv, additionalData: aad}, key, plaintext);
  return concat(enc, new Uint8Array(body));
}
