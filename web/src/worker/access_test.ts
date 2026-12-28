import { test } from "udone:test";
import { assertEquals } from "../test_assert.ts";
import { Access } from "./access.ts";

const team = "https://example.cloudflareaccess.com";
const algorithm = { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" };
const pair = (): Promise<CryptoKeyPair> =>
  crypto.subtle.generateKey({ ...algorithm, modulusLength: 2048, publicExponent: new Uint8Array([1, 0, 1]) }, true, ["sign", "verify"]);
const keys = await pair();
const served = { ...await crypto.subtle.exportKey("jwk", keys.publicKey), kid: "k" };
const access = new Access(team, "aud", () => Promise.resolve(Response.json({ keys: [served] })));

const base64url = (bytes: Uint8Array): string =>
  btoa(String.fromCharCode(...bytes)).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");

async function request(claims: Record<string, unknown>, key = keys.privateKey): Promise<Request> {
  const good = { iss: team, aud: ["aud"], exp: Date.now() / 1000 + 60, email: "a@example.com" };
  const encode = (value: unknown): Uint8Array<ArrayBuffer> => new TextEncoder().encode(typeof value === "string" ? value : JSON.stringify(value));
  const text = [{ alg: "RS256", kid: "k" }, { ...good, ...claims }].map((part) => base64url(encode(part))).join(".");
  const signature = new Uint8Array(await crypto.subtle.sign(algorithm, key, encode(text)));
  return new Request("https://cms.example/app/api/schema", { headers: { "Cf-Access-Jwt-Assertion": `${text}.${base64url(signature)}` } });
}

test("tells who sent a request that Access let through", async () => {
  assertEquals(await access.who(await request({})), "a@example.com");
});

const refused: Readonly<Record<string, () => Promise<Request> | Request>> = {
  "one without the header": () => new Request("https://cms.example/app/api/schema"),
  "one for another application": () => request({ aud: ["other"] }),
  "one of another team": () => request({ iss: "https://other.cloudflareaccess.com" }),
  "one of no person": () => request({ email: undefined }),
  "one that has ended": () => request({ exp: Date.now() / 1000 - 1 }),
  "one signed with another key": async () => request({}, (await pair()).privateKey),
};
for (const [name, make] of Object.entries(refused)) {
  test(`refuses ${name}`, async () => {
    assertEquals(await access.who(await make()), null);
  });
}
