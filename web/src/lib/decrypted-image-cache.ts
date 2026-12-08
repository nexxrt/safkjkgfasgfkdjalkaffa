const MAX_IMAGE_CACHE = 80;
const decryptedImageUrlCache = new Map<string, string>();

export function getCachedImageUrl(key: string): string | null {
  const hit = decryptedImageUrlCache.get(key);
  if (!hit) return null;
  decryptedImageUrlCache.delete(key);
  decryptedImageUrlCache.set(key, hit);
  return hit;
}

export function setCachedImageUrl(key: string, url: string) {
  if (decryptedImageUrlCache.has(key)) {
    decryptedImageUrlCache.delete(key);
  } else if (decryptedImageUrlCache.size >= MAX_IMAGE_CACHE) {
    const oldestKey = decryptedImageUrlCache.keys().next().value;
    if (oldestKey) {
      const oldestUrl = decryptedImageUrlCache.get(oldestKey);
      decryptedImageUrlCache.delete(oldestKey);
      if (oldestUrl && typeof URL !== "undefined" && typeof URL.revokeObjectURL === "function") {
        URL.revokeObjectURL(oldestUrl);
      }
    }
  }
  decryptedImageUrlCache.set(key, url);
}

/** Revokes all cached object URLs and empties the image cache (e.g. on logout). */
export function clearDecryptedImageCache(): void {
  for (const url of decryptedImageUrlCache.values()) {
    if (typeof URL !== "undefined" && typeof URL.revokeObjectURL === "function") {
      URL.revokeObjectURL(url);
    }
  }
  decryptedImageUrlCache.clear();
}

export function getDecryptedImageCacheSize(): number {
  return decryptedImageUrlCache.size;
}
