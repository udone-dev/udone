import type { Framework } from "./compiler.ts";

export type SharedState = {
  framework: Framework;
  files: Record<string, string>;
  active?: string;
};

const HASH_PREFIX = "#v1=";
const MAX_DECOMPRESSED_BYTES = 2 * 1024 * 1024;

function isSafePath(p: string): boolean {
  if (!p || p.startsWith("/") || p.endsWith("/") || p.includes("\\") || p.includes("//")) {
    return false;
  }
  if (/[\x00-\x1f\x7f]/.test(p)) return false;
  for (const seg of p.split("/")) {
    if (!seg || seg === "." || seg === ".." || seg === "__proto__" || seg === "constructor" || seg === "prototype") {
      return false;
    }
  }
  return true;
}

function toBase64Url(bytes: Uint8Array): string {
  let binary = "";
  for (let i = 0; i < bytes.length; i++) {
    binary += String.fromCharCode(bytes[i]);
  }
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function fromBase64Url(encoded: string): Uint8Array {
  const padded = encoded.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (encoded.length % 4)) % 4);
  const binary = atob(padded);
  const out = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    out[i] = binary.charCodeAt(i);
  }
  return out;
}

async function compress(bytes: Uint8Array): Promise<Uint8Array> {
  if (typeof CompressionStream === "undefined") return bytes;
  const stream = new Blob([bytes as BlobPart]).stream().pipeThrough(new CompressionStream("deflate-raw"));
  return new Uint8Array(await new Response(stream).arrayBuffer());
}

async function decompress(bytes: Uint8Array): Promise<Uint8Array> {
  if (typeof DecompressionStream === "undefined") {
    if (bytes.byteLength > MAX_DECOMPRESSED_BYTES) {
      throw new Error("Shared payload too large");
    }
    return bytes;
  }
  const stream = new Blob([bytes as BlobPart]).stream().pipeThrough(new DecompressionStream("deflate-raw"));
  const reader = stream.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      total += value.byteLength;
      if (total > MAX_DECOMPRESSED_BYTES) {
        await reader.cancel();
        throw new Error("Shared payload exceeds 2 MiB limit");
      }
      chunks.push(value);
    }
  } finally {
    reader.releaseLock();
  }
  const out = new Uint8Array(total);
  let offset = 0;
  for (const c of chunks) {
    out.set(c, offset);
    offset += c.byteLength;
  }
  return out;
}

export async function encodeShareHash(state: SharedState): Promise<string> {
  const json = JSON.stringify(state);
  const raw = new TextEncoder().encode(json);
  const compressed = await compress(raw);
  return HASH_PREFIX + toBase64Url(compressed);
}

export async function decodeShareHash(hash: string): Promise<SharedState | null> {
  if (!hash.startsWith(HASH_PREFIX)) return null;
  try {
    const compressed = fromBase64Url(hash.slice(HASH_PREFIX.length));
    const raw = await decompress(compressed);
    const parsed = JSON.parse(new TextDecoder().decode(raw)) as Partial<SharedState>;
    if (
      (parsed.framework !== "react" && parsed.framework !== "solid" && parsed.framework !== "preact") ||
      !parsed.files ||
      typeof parsed.files !== "object" ||
      Array.isArray(parsed.files)
    ) {
      return null;
    }
    const files: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed.files)) {
      if (typeof k === "string" && typeof v === "string" && isSafePath(k)) {
        files[k] = v;
      }
    }
    if (Object.keys(files).length === 0) return null;
    return {
      framework: parsed.framework,
      files,
      active: typeof parsed.active === "string" && Object.hasOwn(files, parsed.active) ? parsed.active : undefined,
    };
  } catch {
    return null;
  }
}
