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
  readonly hasDraft?: boolean;
}

export interface Draft {
  readonly collection: string;
  readonly slug: string;
  readonly locales: Record<string, Record<string, unknown>>;
  readonly updatedBy: string;
  readonly updatedAt: number;
}

export interface EntryResponse {
  readonly collection: string;
  readonly slug: string;
  readonly locales: Record<string, Record<string, unknown>>;
  readonly publishedLocales?: readonly string[];
  readonly draftLocales?: readonly string[];
  readonly hasDraft: boolean;
  readonly draft?: Draft;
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
}

export interface PreviewResponse {
  readonly build: BuildResult;
  readonly previewUrl: string;
}

export interface HealthResponse {
  readonly ok: boolean;
  readonly siteId: string;
  readonly preview: boolean;
  readonly drafts: boolean;
  readonly draftPreview: boolean;
  readonly previewUrl?: string;
  readonly draftPreviewUrl?: string;
  /** Where the site's own pages show the entry as it is written, or empty. */
  readonly liveUrl?: string;
  readonly auth: boolean;
  /** Whether /api/publications says how the site's host gets on. */
  readonly publications?: boolean;
  /** Whether this is the address of several sites, and not one of them. */
  readonly hub?: boolean;
}

export interface HubSite {
  readonly id: string;
  readonly name: string;
}

export interface PublicationResponse {
  readonly state: "running" | "passed" | "failed" | "stopped";
  readonly url?: string;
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
