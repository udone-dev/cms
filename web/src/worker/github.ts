import { isRecord } from "./json.ts";
import { RequestError } from "./errors.ts";

const api = "https://api.github.com";
/** What GitHub takes for the commit of a branch that is not there. */
const none = "0".repeat(40);

/** The text files at some paths of a branch, all as of one commit. */
export interface Snapshot {
  readonly head: string;
  /** By path; null is one too long for GitHub to give it whole. */
  readonly files: ReadonlyMap<string, string | null>;
}

export interface Change {
  readonly path: string;
  /** What the file holds, or null to delete it. */
  readonly content: Uint8Array | null;
}

export interface Message {
  readonly headline: string;
  readonly body: string;
}

export interface Commit {
  readonly id: string;
  readonly message: string;
  /** In milliseconds. */
  readonly date: number;
}

/** Something that is run for a commit, as a build of the site. */
export interface Check {
  /** Of what it is a run: the same commit may have several. */
  readonly name: string;
  /** In milliseconds. */
  readonly started: number;
  /** Null until it ends. */
  readonly conclusion: string | null;
  readonly url: string;
}

/** A branch beside that of the site, by what its last commit says. */
export interface Branch {
  /** Without the folder it was looked up in. */
  readonly name: string;
  readonly head: string;
  readonly body: string;
}

/** Where a site is kept. */
export interface Repository {
  /** Reads files, and the files of folders, without those of folders in them; of the site, or as of another commit. */
  read(paths: readonly string[], commit?: string): Promise<Snapshot>;
  /** Reads one file of any kind. */
  raw(path: string): Promise<ArrayBuffer | null>;
  /** Makes one commit on the branch, if it is still at `head`, and returns its ID. */
  commit(head: string, message: Message, changes: readonly Change[]): Promise<string>;
  /** The last few commits of the branch, the newest first. */
  recent(): Promise<readonly Commit[]>;
  /** What is run for a commit; null if that may not be read. */
  checks(commit: string): Promise<readonly Check[] | null>;
  /** The branches whose names begin with `folder`, which ends in a slash. */
  branches(folder: string): Promise<readonly Branch[]>;
  /**
   * Has a branch be the site with these files, in one commit whose ID it
   * returns; if it is still at `head`, or if that is null, not there yet.
   */
  propose(branch: string, head: string | null, message: Message, files: ReadonlyMap<string, string>): Promise<string>;
  /** Removes a branch, if it is still at `head`. */
  drop(branch: string, head: string): Promise<void>;
}

export interface GitHubOptions {
  readonly appId: string;
  /** The app's private key, as GitHub gives it. */
  readonly appKey: string;
  /** As owner/name. */
  readonly repo: string;
  readonly branch: string;
}

/** A repository on GitHub, as a GitHub App: the people who write need no account. */
export class GitHub implements Repository {
  readonly #options: GitHubOptions;
  #token: { readonly value: string; readonly expires: number } | null = null;

  constructor(options: GitHubOptions) {
    this.#options = options;
  }

  async read(paths: readonly string[], commit?: string): Promise<Snapshot> {
    const at = commit ?? `refs/heads/${this.#options.branch}`;
    const blob = "... on Blob { text isTruncated }";
    const data = await this.#graphql(
      `query($owner: String!, $name: String!, $ref: String!, ${paths.map((_, i) => `$p${i}: String!`).join(", ")}) {
        repository(owner: $owner, name: $name) {
          ref(qualifiedName: $ref) { target { oid } }
          ${paths.map((_, i) => `p${i}: object(expression: $p${i}) { ${blob} ... on Tree { entries { name object { ${blob} } } } }`).join("\n")}
        }
      }`,
      {
        ...this.#ownerAndName(),
        ref: `refs/heads/${this.#options.branch}`,
        ...Object.fromEntries(paths.map((path, i) => [`p${i}`, `${at}:${path}`])),
      },
    );
    const repository = record(data.repository);
    if (!isRecord(repository.ref)) throw new Error(`${this.#options.repo} has no branch ${this.#options.branch}`);
    const files = new Map<string, string | null>();
    const add = (path: string, found: unknown): void => {
      if (!isRecord(found) || typeof found.text !== "string") return;
      files.set(path, found.isTruncated === true ? null : found.text);
    };
    for (const [i, path] of paths.entries()) {
      const found = repository[`p${i}`];
      add(path, found);
      if (!isRecord(found) || !Array.isArray(found.entries)) continue;
      for (const entry of found.entries.map(record)) add(`${path}/${String(entry.name)}`, entry.object);
    }
    return { head: commit ?? String(record(repository.ref.target).oid), files };
  }

  async raw(path: string): Promise<ArrayBuffer | null> {
    const { repo, branch } = this.#options;
    const res = await this.#fetch(
      `/repos/${repo}/contents/${path.split("/").map(encodeURIComponent).join("/")}?ref=${encodeURIComponent(branch)}`,
      await this.#bearer(),
      { headers: { Accept: "application/vnd.github.raw+json" } },
    );
    if (res.status === 404) return null;
    return (await ok(res)).arrayBuffer();
  }

  async commit(head: string, message: Message, changes: readonly Change[]): Promise<string> {
    const data = await this.#graphql(
      "mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid } } }",
      {
        input: {
          branch: { repositoryNameWithOwner: this.#options.repo, branchName: this.#options.branch },
          expectedHeadOid: head,
          message,
          fileChanges: {
            additions: changes.flatMap(({ path, content }) => content ? [{ path, contents: base64(content) }] : []),
            deletions: changes.flatMap(({ path, content }) => content ? [] : [{ path }]),
          },
        },
      },
    );
    return String(record(record(data.createCommitOnBranch).commit).oid);
  }

  async recent(): Promise<readonly Commit[]> {
    const { repo, branch } = this.#options;
    const res = await this.#fetch(`/repos/${repo}/commits?per_page=10&sha=${encodeURIComponent(branch)}`, await this.#bearer());
    const found: unknown = await (await ok(res)).json();
    return (Array.isArray(found) ? found : []).map((each: unknown) => {
      const { sha, commit } = record(each);
      const { message, committer } = record(commit);
      return { id: String(sha), message: String(message), date: Date.parse(String(record(committer).date)) };
    });
  }

  async checks(commit: string): Promise<readonly Check[] | null> {
    const res = await this.#fetch(`/repos/${this.#options.repo}/commits/${commit}/check-runs?per_page=100`, await this.#bearer());
    if (res.status === 403) return null; // the app has no permission "Checks"
    const { check_runs: runs } = record(await (await ok(res)).json());
    return (Array.isArray(runs) ? runs : []).map(record).map(({ name, started_at: started, conclusion, html_url: url }) => ({
      name: String(name),
      started: typeof started === "string" ? Date.parse(started) : Infinity, // one that waits is the newest
      conclusion: typeof conclusion === "string" ? conclusion : null,
      url: String(url),
    }));
  }

  async branches(folder: string): Promise<readonly Branch[]> {
    const found: Branch[] = [];
    for (let after: unknown = null;;) {
      const data = await this.#graphql(
        `query($owner: String!, $name: String!, $folder: String!, $after: String) {
          repository(owner: $owner, name: $name) {
            refs(refPrefix: $folder, first: 100, after: $after) {
              nodes { name target { oid ... on Commit { messageBody } } }
              pageInfo { hasNextPage endCursor }
            }
          }
        }`,
        { ...this.#ownerAndName(), folder: `refs/heads/${folder}`, after },
      );
      const { nodes, pageInfo } = record(record(data.repository).refs);
      for (const { name, target } of (Array.isArray(nodes) ? nodes : []).map(record)) {
        const { oid, messageBody } = record(target);
        found.push({ name: String(name), head: String(oid), body: String(messageBody ?? "") });
      }
      const { hasNextPage, endCursor } = record(pageInfo);
      if (hasNextPage !== true) return found;
      after = endCursor;
    }
  }

  async propose(branch: string, head: string | null, message: Message, files: ReadonlyMap<string, string>): Promise<string> {
    const data = await this.#graphql(
      `query($owner: String!, $name: String!, $ref: String!) {
        repository(owner: $owner, name: $name) { ref(qualifiedName: $ref) { target { oid ... on Commit { tree { oid } } } } }
      }`,
      { ...this.#ownerAndName(), ref: `refs/heads/${this.#options.branch}` },
    );
    const site = record(record(record(data.repository).ref).target);
    const tree = await this.#create("trees", {
      base_tree: record(site.tree).oid,
      tree: [...files].map(([path, content]) => ({ path, content, mode: "100644", type: "blob" })),
    });
    const commit = await this.#create("commits", {
      message: `${message.headline}\n\n${message.body}`,
      tree,
      parents: [site.oid],
    });
    await this.#move(branch, head ?? none, commit);
    return commit;
  }

  drop(branch: string, head: string): Promise<void> {
    return this.#move(branch, head, none);
  }

  /** Makes a Git object and returns its ID. */
  async #create(kind: "trees" | "commits", object: Record<string, unknown>): Promise<string> {
    const res = await this.#fetch(`/repos/${this.#options.repo}/git/${kind}`, await this.#bearer(), {
      method: "POST",
      body: JSON.stringify(object),
    });
    return String(record(await (await ok(res)).json()).sha);
  }

  /** Has a branch go from one commit to another. GitHub refuses if it is not at the first. */
  async #move(branch: string, beforeOid: string, afterOid: string): Promise<void> {
    const { repository } = await this.#graphql(
      "query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { id } }",
      this.#ownerAndName(),
    );
    await this.#graphql("mutation($input: UpdateRefsInput!) { updateRefs(input: $input) { clientMutationId } }", {
      input: {
        repositoryId: record(repository).id,
        refUpdates: [{ name: `refs/heads/${branch}`, beforeOid, afterOid, force: true }],
      },
    });
  }

  async #graphql(query: string, variables: Record<string, unknown>): Promise<Record<string, unknown>> {
    const res = await ok(
      await this.#fetch("/graphql", await this.#bearer(), {
        method: "POST",
        body: JSON.stringify({ query, variables }),
      }),
    );
    const answer = record(await res.json());
    if (Array.isArray(answer.errors)) {
      const errors = answer.errors.map(record);
      if (errors.some((error) => error.type === "STALE_DATA")) {
        throw new RequestError(409, "the site was changed at the same moment; publish again");
      }
      throw new Error(`GitHub: ${errors.map((error) => String(error.message)).join("; ")}`);
    }
    return record(answer.data);
  }

  /** A token for this repository alone, which GitHub ends after an hour. */
  async #bearer(): Promise<string> {
    if (this.#token && this.#token.expires - Date.now() > 5 * 60_000) return this.#token.value;
    const { repo } = this.#options;
    const jwt = await this.#signedAsApp();
    const installation = record(await (await ok(await this.#fetch(`/repos/${repo}/installation`, jwt))).json());
    const issued = record(
      await (await ok(
        await this.#fetch(`/app/installations/${String(installation.id)}/access_tokens`, jwt, {
          method: "POST",
          body: JSON.stringify({ repositories: [this.#ownerAndName().name] }),
        }),
      )).json(),
    );
    this.#token = { value: String(issued.token), expires: Date.parse(String(issued.expires_at)) };
    return this.#token.value;
  }

  async #signedAsApp(): Promise<string> {
    const algorithm = { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" };
    const key = await crypto.subtle.importKey("pkcs8", pkcs8(this.#options.appKey), algorithm, false, ["sign"]);
    const now = Math.floor(Date.now() / 1000);
    // A minute back, as GitHub refuses one from its future.
    const claims = { iss: this.#options.appId, iat: now - 60, exp: now + 300 };
    const text = [{ alg: "RS256", typ: "JWT" }, claims].map((part) => base64url(encode(JSON.stringify(part)))).join(".");
    return `${text}.${base64url(new Uint8Array(await crypto.subtle.sign(algorithm, key, encode(text))))}`;
  }

  #fetch(path: string, bearer: string, init: RequestInit = {}): Promise<Response> {
    const headers = new Headers(init.headers);
    headers.set("Authorization", `Bearer ${bearer}`);
    headers.set("User-Agent", "udonecms"); // GitHub refuses a request without one
    return fetch(api + path, { ...init, headers });
  }

  #ownerAndName(): { readonly owner: string; readonly name: string } {
    const [owner = "", name = ""] = this.#options.repo.split("/");
    return { owner, name };
  }
}

async function ok(res: Response): Promise<Response> {
  if (!res.ok) throw new Error(`GitHub answered ${res.status}: ${(await res.text()).slice(0, 300)}`);
  return res;
}

function record(value: unknown): Record<string, unknown> {
  if (!isRecord(value)) throw new Error("GitHub gave an answer of another shape");
  return value;
}

/** GitHub gives keys as PKCS #1, which Web Crypto does not read; PKCS #8 is that in an envelope. */
function pkcs8(pem: string): Uint8Array<ArrayBuffer> {
  const der = Uint8Array.from(atob(pem.replace(/-----[^-]+-----|\s/g, "")), (c) => c.charCodeAt(0));
  const rsa = [0x02, 0x01, 0x00, 0x30, 0x0d, 0x06, 0x09, 0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x01, 0x01, 0x05, 0x00];
  return tagged(0x30, Uint8Array.from([...rsa, ...tagged(0x04, der)]));
}

function tagged(tag: number, content: Uint8Array): Uint8Array<ArrayBuffer> {
  return Uint8Array.from([tag, 0x82, content.length >> 8, content.length & 0xff, ...content]);
}

function encode(text: string): Uint8Array<ArrayBuffer> {
  return new TextEncoder().encode(text);
}

function base64(bytes: Uint8Array): string {
  let binary = "";
  // By pieces: a character at a time takes more memory than a Worker has for a photo.
  for (let at = 0; at < bytes.length; at += 0x8000) binary += String.fromCharCode(...bytes.subarray(at, at + 0x8000));
  return btoa(binary);
}

function base64url(bytes: Uint8Array): string {
  return base64(bytes).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");
}
