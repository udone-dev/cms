import { isRecord } from "./json.ts";

/** Checks that Cloudflare Access let a request through, which it says in a signed header. */
export class Access {
  readonly #team: string;
  readonly #audience: string;
  readonly #fetch: (url: string) => Promise<Response>;
  #keys: readonly (JsonWebKey & { readonly kid?: string })[] = [];

  /** `team` is as https://example.cloudflareaccess.com; `audience` is the application's AUD tag. */
  constructor(team: string, audience: string, get: (url: string) => Promise<Response> = (url) => fetch(url)) {
    this.#team = team;
    this.#audience = audience;
    this.#fetch = get;
  }

  async allows(request: Request): Promise<boolean> {
    const [header, claims, signature, ...rest] = (request.headers.get("Cf-Access-Jwt-Assertion") ?? "").split(".");
    if (!header || !claims || !signature || rest.length > 0) return false;
    try {
      const { kid } = decode(header);
      const { iss, aud, exp } = decode(claims);
      if (iss !== this.#team || !Array.isArray(aud) || !aud.includes(this.#audience)) return false;
      if (typeof exp !== "number" || exp * 1000 < Date.now()) return false;
      const key = typeof kid === "string" ? await this.#key(kid) : undefined;
      if (!key) return false;
      const algorithm = { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" };
      return await crypto.subtle.verify(
        algorithm,
        await crypto.subtle.importKey("jwk", key, algorithm, false, ["verify"]),
        bytes(signature),
        new TextEncoder().encode(`${header}.${claims}`),
      );
    } catch (err) {
      console.error("access:", err);
      return false;
    }
  }

  /** Access changes its keys every few weeks, so one not known is looked up. */
  async #key(kid: string): Promise<JsonWebKey | undefined> {
    const known = this.#keys.find((key) => key.kid === kid);
    if (known) return known;
    const res = await this.#fetch(`${this.#team}/cdn-cgi/access/certs`);
    if (!res.ok) throw new Error(`the keys of Access: ${res.status}`);
    const { keys }: { keys: (JsonWebKey & { kid?: string })[] } = await res.json();
    this.#keys = keys;
    return keys.find((key) => key.kid === kid);
  }
}

function decode(part: string): Record<string, unknown> {
  const value: unknown = JSON.parse(new TextDecoder().decode(bytes(part)));
  if (!isRecord(value)) throw new Error("not a JWT");
  return value;
}

function bytes(base64url: string): Uint8Array<ArrayBuffer> {
  return Uint8Array.from(atob(base64url.replaceAll("-", "+").replaceAll("_", "/")), (c) => c.charCodeAt(0));
}
