import type { HealthResponse } from "../types.ts";
import { Access } from "./access.ts";
import type { Fields } from "./document.ts";
import { siteState } from "./deployment.ts";
import { RequestError } from "./errors.ts";
import { GitHub, type Repository } from "./github.ts";
import { isRecord } from "./json.ts";
import { Site, type Versions } from "./site.ts";

/** See the README, "In the browser alone". */
export interface Env {
  /** Not there until it is given to the Worker. */
  readonly SITES?: string;
  readonly GITHUB_APP_ID: string;
  readonly GITHUB_APP_KEY: string;
  readonly ACCESS_TEAM: string;
  readonly ACCESS_AUD: string;
}

const maxUpload = 10 << 20;
const base = "/app/api/";

// Kept between requests for their keys and tokens. A Worker has one Env.
let kept: { readonly access: Access; readonly sites: Sites } | null = null;

/** Where each site is kept, by its name: its repository's, as owner/name. */
export type Sites = ReadonlyMap<string, Repository>;

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    kept ??= {
      access: new Access(env.ACCESS_TEAM, env.ACCESS_AUD),
      sites: new Map((env.SITES ?? "").split(/\s+/).filter(Boolean).map((site) => {
        const [, repo = site, branch = "main"] = /^(.+?)@(.+)$/.exec(site) ?? [];
        return [repo, new GitHub({ appId: env.GITHUB_APP_ID, appKey: env.GITHUB_APP_KEY, repo, branch })];
      })),
    };
    const writer = await kept.access.who(request);
    if (writer === null) return Response.json({ error: "sign in again" }, { status: 401 });
    return answer(request, kept.sites, writer);
  },
};

/** Answers what the editor asks, as internal/server does for `udonecms serve`. `writer` is an email address. */
export async function answer(request: Request, sites: Sites, writer: string): Promise<Response> {
  try {
    // A form of another website cannot set this header.
    if (request.method !== "GET" && request.headers.get("X-Requested-With") !== "udone-cms") {
      throw new RequestError(403, "missing csrf header");
    }
    const path = new URL(request.url).pathname;
    if (!path.startsWith(base)) throw new RequestError(404, "not found");
    const parts = path.slice(base.length).split("/").map(decodeURIComponent);
    // By the whole path: the owner of a site may be named health, too.
    switch (`${request.method} ${parts.join("/")}`) {
      case "GET health": {
        const names = [...sites.keys()];
        const health: HealthResponse = {
          ok: true,
          siteId: names[0] ?? "",
          sites: names,
          preview: false,
          draftPreview: false,
          siteState: true,
          sharedDrafts: true,
          auth: false,
        };
        return Response.json(health);
      }
      case "GET auth/me": // by Access, before the editor
        return Response.json({ authEnabled: false });
    }
    const [owner = "", repo = "", area = "", name = "", entries, slug = "", action] = parts;
    const repository = sites.get(`${owner}/${repo}`);
    if (repository === undefined) throw new RequestError(404, "there is no such site here; load the page again");
    switch (`${request.method} ${area}`) {
      case "GET site":
        return Response.json(await siteState(repository));
      case "GET schema":
        return Response.json((await Site.open(repository, writer)).schema);
      case "GET media":
        return upload(name, await (await Site.open(repository, writer)).media(name));
      case "POST media":
        return Response.json({ url: await saveUpload(request, await Site.open(repository, writer)) }, { status: 201 });
    }
    if (area !== "collections" || entries !== "entries") throw new RequestError(404, "not found");
    const site = await Site.open(repository, writer);
    switch (`${request.method} ${slug === "" ? "all" : action ?? "one"}`) {
      case "GET all":
        return Response.json(await site.list(name));
      case "POST all": {
        const sent = await payload(request);
        return Response.json(await site.save(name, sent.slug, sent.locales, {}, true), { status: 201 });
      }
      case "GET one":
        return Response.json(await site.get(name, slug));
      case "DELETE one":
        return Response.json(await site.delete(name, slug));
      case "PUT draft": {
        const sent = await payload(request);
        return Response.json(await site.share(name, slug, sent.locales, sent.from, sent.shared));
      }
      case "POST publish": {
        const sent = await payload(request);
        return Response.json(await site.save(name, slug, sent.locales, sent.from, false));
      }
    }
    throw new RequestError(404, "not found");
  } catch (err) {
    if (err instanceof RequestError) return Response.json({ error: err.message }, { status: err.status });
    console.error(err);
    return Response.json({ error: err instanceof Error ? err.message : "failed" }, { status: 502 });
  }
}

interface Payload {
  readonly slug: string;
  readonly locales: Record<string, Fields>;
  readonly from: Versions;
  /** The ID of the shared draft that is known; "" if none is. */
  readonly shared: string;
}

async function payload(request: Request): Promise<Payload> {
  const sent: unknown = await request.json();
  if (!isRecord(sent) || !isRecord(sent.locales)) throw new RequestError(400, "no entry was sent");
  const locales: Record<string, Fields> = {};
  for (const [locale, fields] of Object.entries(sent.locales)) {
    if (!isRecord(fields)) throw new RequestError(400, "no entry was sent");
    locales[locale] = fields;
  }
  const from: Record<string, string> = {};
  for (const [locale, version] of Object.entries(isRecord(sent.from) ? sent.from : {})) from[locale] = String(version);
  return {
    slug: typeof sent.slug === "string" ? sent.slug.trim() : "",
    locales,
    from,
    shared: typeof sent.shared === "string" ? sent.shared : "",
  };
}

async function saveUpload(request: Request, site: Site): Promise<string> {
  const file = (await request.formData()).get("file");
  if (!(file instanceof File)) throw new RequestError(400, "no file was sent");
  if (file.size > maxUpload) throw new RequestError(413, "the file is larger than 10 MB");
  return site.upload(file.name, new Uint8Array(await file.arrayBuffer()));
}

function upload(name: string, content: ArrayBuffer): Response {
  const type = types[name.slice(name.lastIndexOf(".") + 1).toLowerCase()] ?? "application/octet-stream";
  return new Response(content, {
    // An upload may be an SVG with a script, which must not run here.
    headers: { "Content-Type": type, "Content-Security-Policy": "sandbox", "X-Content-Type-Options": "nosniff" },
  });
}

const types: Readonly<Record<string, string>> = {
  avif: "image/avif",
  gif: "image/gif",
  jpeg: "image/jpeg",
  jpg: "image/jpeg",
  png: "image/png",
  svg: "image/svg+xml",
  webp: "image/webp",
};
