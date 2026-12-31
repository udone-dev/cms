export type StatusKind = "ok" | "err";

export type LocaleStatus = "published" | "draft" | "missing";

export type FieldWidget =
  | "string"
  | "text"
  | "markdown"
  | "datetime"
  | "image"
  | "select"
  | "boolean"
  | "number"
  | "object"
  | "list"
  | "authors";

export interface SchemaI18n {
  readonly structure?: string;
  readonly locales?: readonly string[];
  readonly defaultLocale?: string;
}

export interface Field {
  readonly name: string;
  readonly label?: string;
  readonly widget: FieldWidget;
  readonly required: boolean;
  readonly hint?: string;
  readonly default?: unknown;
  readonly i18n?: string;
  readonly format?: string;
  readonly dateFormat?: string;
  readonly timeFormat?: boolean | string;
  readonly pickerUtc?: boolean;
  readonly summary?: string;
  readonly options?: readonly string[];
  readonly fields?: readonly Field[];
}

export interface Collection {
  readonly name: string;
  readonly label?: string;
  readonly labelSingular?: string;
  readonly folder: string;
  readonly i18n: boolean;
  readonly create: boolean;
  readonly delete: boolean;
  readonly slug?: string;
  readonly previewPath?: string;
  /** Where the site has its page that shows drafts, if it has one. */
  readonly draftPath?: string;
  readonly summary?: string;
  readonly sortableFields?: readonly string[];
  readonly fields: readonly Field[];
}

export interface Author {
  readonly id: string;
  readonly name: string;
}

export interface Schema {
  readonly i18n?: SchemaI18n;
  readonly siteUrl?: string;
  readonly mediaFolder?: string;
  readonly publicFolder?: string;
  readonly authors?: readonly Author[];
  readonly collections: readonly Collection[];
}

export interface EntrySummary {
  readonly slug: string;
  readonly summary: string;
  readonly date?: string;
  readonly locales?: readonly string[];
  /** Whether this browser has a draft of it. */
  readonly hasDraft?: boolean;
  /** The email address of who last shared a draft of it, if one is shared. */
  readonly sharedBy?: string;
}

/** A draft that is where everyone who writes to the site can go on with it. */
export interface SharedDraft {
  /** Another each time it is shared. */
  readonly id: string;
  readonly by: string;
  readonly locales: Readonly<Record<string, Readonly<Record<string, unknown>>>>;
  /** The versions of the entry it was begun from, by locale; "" is that there was none. */
  readonly from: Readonly<Record<string, string>>;
}

export interface EntryResponse {
  readonly collection: string;
  readonly slug: string;
  readonly locales: Record<string, Record<string, unknown>>;
  /** Tells, by locale, whether a file is still the one that was read; {} if the entry is not on the site. */
  readonly versions: Readonly<Record<string, string>>;
  readonly shared?: SharedDraft;
}

export interface BuildResult {
  readonly ran: boolean;
  readonly ok: boolean;
  readonly durationMs: number;
  readonly output?: string;
}

export interface SaveResult {
  readonly commit?: string;
  readonly pushed?: boolean;
  readonly pushError?: string;
  readonly build?: BuildResult;
  /** Those of the files written, by locale. */
  readonly versions?: Readonly<Record<string, string>>;
}

/** Whether the site has what was published. */
export type SiteState =
  | { readonly state: "updating" }
  | { readonly state: "updated" }
  | { readonly state: "failed"; readonly url: string };

export interface PreviewResponse {
  readonly build: BuildResult;
  readonly previewUrl: string;
}

export interface HealthResponse {
  readonly ok: boolean;
  readonly siteId: string;
  /** The sites to choose from, if this server has a choice; api/<site>/ is then what api/ is of a single one. */
  readonly sites?: readonly string[];
  readonly preview: boolean;
  readonly draftPreview: boolean;
  readonly previewUrl?: string;
  readonly draftPreviewUrl?: string;
  /** Whether api/site tells how the site gets on. */
  readonly siteState?: boolean;
  /** Whether drafts can be shared. */
  readonly sharedDrafts?: boolean;
  readonly auth: boolean;
}

export interface UserInfo {
  readonly id: string;
  readonly email: string;
  readonly role: string;
  readonly author: string;
  readonly createdAt: number;
}

export interface AuthMeResponse {
  readonly authEnabled: boolean;
  readonly user?: UserInfo | null;
  readonly passkeyCount?: number;
}

export interface PasskeyBeginResponse {
  readonly challengeId: string;
  readonly options: {
    readonly publicKey: Record<string, unknown>;
  };
}

export interface MediaUploadResponse {
  readonly url: string;
}
