import { xchacha20poly1305 } from "@noble/ciphers/chacha.js";
import { hkdf } from "@noble/hashes/hkdf.js";
import { sha256 } from "@noble/hashes/sha2.js";
import { b64uDecode, b64uEncode, randomBytes } from "./crypto";

export interface IndexedChatEntry {
  message_id: string;
  channel_id: string;
  sender_user_id: string;
  created_at: number;
  text: string;
  file_name?: string;
}

export interface SearchFilterOptions {
  query?: string;
  channelId?: string;
  authorUserId?: string;
  fromUnix?: number;
  toUnix?: number;
  attachmentType?: "all" | "files" | "images" | "links";
}

const enc = new TextEncoder();
const dec = new TextDecoder();
const DB_NAME = "hypercord_e2ee_search_v1";
const STORE_NAME = "entries";

export function deriveLocalIndexKey(kekBytes: Uint8Array): Uint8Array {
  if (kekBytes.length !== 32) {
    throw new Error("KEK must be 32 bytes for local encrypted search index.");
  }
  return hkdf(sha256, kekBytes, undefined, enc.encode("hc_local_idx_v1"), 32);
}

export function encryptIndexRecord(indexKey: Uint8Array, entry: IndexedChatEntry): { id: string; n: string; c: string } {
  const nonce = randomBytes(24);
  const aad = enc.encode(entry.message_id);
  const ct = xchacha20poly1305(indexKey, nonce, aad).encrypt(enc.encode(JSON.stringify(entry)));
  return { id: entry.message_id, n: b64uEncode(nonce), c: b64uEncode(ct) };
}

export function decryptIndexRecord(
  indexKey: Uint8Array,
  rec: { id: string; n: string; c: string },
): IndexedChatEntry | null {
  try {
    const aad = enc.encode(rec.id);
    const plain = xchacha20poly1305(indexKey, b64uDecode(rec.n), aad).decrypt(b64uDecode(rec.c));
    return JSON.parse(dec.decode(plain)) as IndexedChatEntry;
  } catch {
    return null;
  }
}

export function filterIndexedEntries(
  entries: readonly IndexedChatEntry[],
  opts: SearchFilterOptions,
): IndexedChatEntry[] {
  const q = (opts.query ?? "").trim().toLowerCase();
  const imgRe = /\.(png|jpe?g|gif|webp|bmp|avif)$/i;
  const linkRe = /https?:\/\/\S+/i;

  return entries
    .filter((e) => {
      if (opts.channelId && opts.channelId !== "all" && e.channel_id !== opts.channelId) return false;
      if (opts.authorUserId && e.sender_user_id !== opts.authorUserId) return false;
      if (opts.fromUnix && e.created_at < opts.fromUnix) return false;
      if (opts.toUnix && e.created_at > opts.toUnix) return false;
      if (opts.attachmentType === "files" && !e.file_name) return false;
      if (opts.attachmentType === "images" && (!e.file_name || !imgRe.test(e.file_name))) return false;
      if (opts.attachmentType === "links" && !linkRe.test(e.text)) return false;
      if (q) {
        const hay = `${e.text} ${e.file_name ?? ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    })
    .sort((a, b) => b.created_at - a.created_at);
}

function openIndexDB(): Promise<IDBDatabase | null> {
  if (typeof indexedDB === "undefined") return Promise.resolve(null);
  return new Promise((resolve) => {
    try {
      const req = indexedDB.open(DB_NAME, 1);
      req.onupgradeneeded = () => {
        const db = req.result;
        if (!db.objectStoreNames.contains(STORE_NAME)) {
          db.createObjectStore(STORE_NAME, { keyPath: "id" });
        }
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => resolve(null);
    } catch {
      resolve(null);
    }
  });
}

/** Persists encrypted message metadata records into IndexedDB (zero plaintext on disk). */
export async function upsertEncryptedSearchEntries(kekBytes: Uint8Array, entries: IndexedChatEntry[]): Promise<void> {
  if (entries.length === 0) return;
  const db = await openIndexDB();
  if (!db) return;
  const key = deriveLocalIndexKey(kekBytes);
  try {
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction(STORE_NAME, "readwrite");
      const st = tx.objectStore(STORE_NAME);
      for (const e of entries) {
        if (!e.message_id) continue;
        st.put(encryptIndexRecord(key, e));
      }
      tx.oncomplete = () => resolve();
      tx.onerror = () => reject(tx.error);
    });
  } finally {
    key.fill(0);
    db.close();
  }
}

/** Searches across all encrypted IndexedDB records locally in RAM and zeroes the derived key immediately. */
export async function searchEncryptedIndex(
  kekBytes: Uint8Array,
  opts: SearchFilterOptions,
): Promise<IndexedChatEntry[]> {
  const db = await openIndexDB();
  if (!db) return [];
  const key = deriveLocalIndexKey(kekBytes);
  try {
    const raw = await new Promise<Array<{ id: string; n: string; c: string }>>((resolve) => {
      const tx = db.transaction(STORE_NAME, "readonly");
      const req = tx.objectStore(STORE_NAME).getAll();
      req.onsuccess = () => resolve((req.result || []) as Array<{ id: string; n: string; c: string }>);
      req.onerror = () => resolve([]);
    });
    const decrypted: IndexedChatEntry[] = [];
    for (const r of raw) {
      const entry = decryptIndexRecord(key, r);
      if (entry) decrypted.push(entry);
    }
    return filterIndexedEntries(decrypted, opts);
  } finally {
    key.fill(0);
    db.close();
  }
}

export async function deleteEncryptedSearchEntry(messageId: string): Promise<void> {
  if (!messageId) return;
  const db = await openIndexDB();
  if (!db) return;
  try {
    await new Promise<void>((resolve) => {
      const tx = db.transaction(STORE_NAME, "readwrite");
      tx.objectStore(STORE_NAME).delete(messageId);
      tx.oncomplete = () => resolve();
      tx.onerror = () => resolve();
    });
  } finally {
    db.close();
  }
}

export async function clearEncryptedSearchIndex(): Promise<void> {
  const db = await openIndexDB();
  if (!db) return;
  try {
    await new Promise<void>((resolve) => {
      const tx = db.transaction(STORE_NAME, "readwrite");
      tx.objectStore(STORE_NAME).clear();
      tx.oncomplete = () => resolve();
      tx.onerror = () => resolve();
    });
  } finally {
    db.close();
  }
}
