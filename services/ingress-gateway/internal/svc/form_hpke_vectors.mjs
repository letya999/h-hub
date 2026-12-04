import assert from "node:assert/strict";

// RFC 9180, A.3.1 Base, sequence number 0. Form submissions use a fresh
// encapsulation each time, so sequence 0 is the only seal operation.
const hex = value => Buffer.from(value, "hex");
const suite = {name: "ECDH", namedCurve: "P-256"};
const enc = hex("04a92719c6195d5085104f469a8b9814d5838ff72b60501e2c4466e5e67b325ac98536d7b61a1af4b78e5b7f951c0900be863c403ce65c9bfcb9382657222d18c4");
const recipient = hex("04fe8c19ce0905191ebc298a9245792531f26f0cece2460639e8bc39cb7f706a826a779b4cf969b8a0e539c7f62fb3d30ad6aa8f80e30f1d128aafd68a2ce72ea0");
const privateScalar = hex("4995788ef4b9d6132b249ce59a77281493eb39af373d236a1fe415cb0c2d7beb");
const ephemeral = {
  publicKey: await crypto.subtle.importKey("raw", enc, suite, true, []),
  privateKey: await crypto.subtle.importKey("jwk", {
    kty: "EC", crv: "P-256", d: privateScalar.toString("base64url"),
    x: enc.subarray(1, 33).toString("base64url"), y: enc.subarray(33).toString("base64url"),
  }, suite, false, ["deriveBits"]),
};
const blob = await sealWithEphemeral(ephemeral, recipient, hex("4f6465206f6e2061204772656369616e2055726e"),
  hex("436f756e742d30"), hex("4265617574792069732074727574682c20747275746820626561757479"));
assert.deepEqual(Buffer.from(blob.subarray(0, 65)), enc);
assert.equal(Buffer.from(blob.subarray(65)).toString("hex"),
  "5ad590bb8baa577f8619db35a36311226a896e7342a6d836d8b7bcd2f20b6c7f9076ac232e3ab2523f39513434");

// Exercise the actual random-key browser wrapper for the Go recipient test.
console.log(await sealFormFields({PublicKey: recipient.toString("base64"), Context: to64(utf8("form-fixture-aad"))},
  {api_key: "synthetic-cross-language-canary"}));
