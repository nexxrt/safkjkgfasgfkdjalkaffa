import { encryptAeadBytes } from "./crypto";
import { createFileAeadWorkerSession } from "./file-aead-worker-client";
import {
  FILE_V2_AEAD_OVERHEAD_BYTES,
  FILE_V2_MAX_ENCRYPTED_CHUNK_BYTES,
  FILE_V2_PLAIN_CHUNK_BYTES,
  fileV2ChunkAad,
  fileV2ChunkCount,
  fileV2PlainChunkSize,
  validateFileV2Metadata,
  type FileTransferV2Metadata,
} from "./file-transfer-v2";

export interface FileTransferProgress {
  id: string;
  direction: "upload" | "download";
  fileName: string;
  phase: "compressing" | "encrypting" | "uploading" | "downloading" | "decrypting" | "done" | "error";
  loadedBytes: number;
  totalBytes: number;
  percent: number;
  error?: string;
}

export interface ResumableUploadStatus {
  upload_id: string;
  status: string;
  size: number;
  chunk_count: number;
  received_chunks: number[];
}

export function computeTransferPercent(loaded: number, total: number): number {
  if (total <= 0) return loaded > 0 ? 100 : 0;
  return Math.max(0, Math.min(100, Math.round((loaded / total) * 100)));
}

/**
 * Resumable Server File Transfer v3 helper: queries already-received chunks on retry
 * and skips re-uploading completed chunks while reporting live per-chunk progress.
 */
export async function uploadFileV3Resumable(
  file: Blob,
  fileKey: Uint8Array,
  fileId: string,
  receivedChunks: ReadonlySet<number>,
  sendChunk: (chunkIndex: number, packet: Uint8Array) => Promise<void>,
  onProgress?: (loadedBytes: number, totalBytes: number, chunkIndex: number, chunkCount: number) => void,
): Promise<void> {
  if (fileKey.length !== 32) {
    throw new Error("File encryption key must be 32 bytes.");
  }
  const totalBytes = file.size;
  const chunkCount = fileV2ChunkCount(totalBytes);
  const metadata: FileTransferV2Metadata = {
    fileId,
    fileSize: totalBytes,
    chunkCount,
    chunkSize: FILE_V2_PLAIN_CHUNK_BYTES,
  };
  validateFileV2Metadata(metadata);

  let completedBytes = 0;
  let completedChunks = 0;

  for (const idx of receivedChunks) {
    if (Number.isInteger(idx) && idx >= 0 && idx < chunkCount) {
      completedBytes += fileV2PlainChunkSize(totalBytes, idx);
      completedChunks += 1;
    }
  }
  if (completedBytes > 0) {
    onProgress?.(completedBytes, totalBytes, completedChunks, chunkCount);
  }

  const worker = await createFileAeadWorkerSession(fileKey);
  try {
    for (let chunkIndex = 0; chunkIndex < chunkCount; chunkIndex++) {
      if (receivedChunks.has(chunkIndex)) {
        // Skip reading and encrypting already-received chunks on resume!
        continue;
      }
      const plainSize = fileV2PlainChunkSize(totalBytes, chunkIndex);
      const start = chunkIndex * FILE_V2_PLAIN_CHUNK_BYTES;
      const plain = new Uint8Array(await file.slice(start, start + plainSize).arrayBuffer());
      if (plain.length !== plainSize) {
        plain.fill(0);
        throw new Error("Source file changed while it was being encrypted.");
      }
      const aad = fileV2ChunkAad(metadata, chunkIndex);
      let packet: Uint8Array;
      if (worker) {
        packet = await worker.encrypt(plain, aad);
      } else {
        try {
          packet = encryptAeadBytes(fileKey, plain, aad);
        } finally {
          plain.fill(0);
          aad.fill(0);
        }
      }
      if (
        packet.length !== plainSize + FILE_V2_AEAD_OVERHEAD_BYTES ||
        packet.length > FILE_V2_MAX_ENCRYPTED_CHUNK_BYTES
      ) {
        packet.fill(0);
        throw new Error("Encrypted file chunk has an invalid size.");
      }
      try {
        await sendChunk(chunkIndex, packet);
      } finally {
        packet.fill(0);
      }
      completedBytes = Math.min(totalBytes, completedBytes + plainSize);
      completedChunks += 1;
      onProgress?.(completedBytes, totalBytes, completedChunks, chunkCount);
    }
  } finally {
    await worker?.close();
  }
}

/**
 * Wraps a fetch ReadableStream so callers receive real-time byte download progress
 * (used for Kanban feature 9400c21e file download progress bars).
 */
export function wrapStreamWithDownloadProgress(
  source: ReadableStream<Uint8Array>,
  totalBytes: number,
  onProgress: (loadedBytes: number, totalBytes: number, percent: number) => void,
): ReadableStream<Uint8Array> {
  let loaded = 0;
  const reader = source.getReader();
  return new ReadableStream<Uint8Array>({
    async pull(controller) {
      const { done, value } = await reader.read();
      if (done) {
        onProgress(totalBytes > 0 ? totalBytes : loaded, totalBytes > 0 ? totalBytes : loaded, 100);
        controller.close();
        return;
      }
      if (value) {
        loaded += value.byteLength;
        onProgress(loaded, totalBytes, computeTransferPercent(loaded, totalBytes));
        controller.enqueue(value);
      }
    },
    cancel(reason) {
      return reader.cancel(reason);
    },
  });
}

/**
 * Reads image natural dimensions (for zero-layout-shift virtualization metadata)
 * and compresses oversized JPEG/PNG/WebP photos (>2 MiB or >2048px) client-side before encryption.
 */
export async function prepareImageAttachment(
  file: File,
  opts?: { maxDimension?: number; maxBytesBeforeCompress?: number; quality?: number },
): Promise<{ file: File; width?: number; height?: number; compressed: boolean }> {
  if (typeof document === "undefined" || !/^image\/(jpeg|jpg|png|webp)$/i.test(file.type)) {
    return { file, compressed: false };
  }
  const maxDim = opts?.maxDimension ?? 2048;
  const threshold = opts?.maxBytesBeforeCompress ?? 2 * 1024 * 1024;
  const quality = opts?.quality ?? 0.84;

  try {
    const imgUrl = URL.createObjectURL(file);
    try {
      const img = await new Promise<HTMLImageElement>((resolve, reject) => {
        const el = new Image();
        el.onload = () => resolve(el);
        el.onerror = () => reject(new Error("image load failed"));
        el.src = imgUrl;
      });
      const origW = img.naturalWidth || img.width;
      const origH = img.naturalHeight || img.height;
      const needsResize = origW > maxDim || origH > maxDim;
      if (!needsResize && file.size <= threshold) {
        return { file, width: origW, height: origH, compressed: false };
      }
      const scale = needsResize ? Math.min(maxDim / origW, maxDim / origH) : 1;
      const targetW = Math.max(1, Math.round(origW * scale));
      const targetH = Math.max(1, Math.round(origH * scale));
      const canvas = document.createElement("canvas");
      canvas.width = targetW;
      canvas.height = targetH;
      const ctx = canvas.getContext("2d");
      if (!ctx) return { file, width: origW, height: origH, compressed: false };
      ctx.drawImage(img, 0, 0, targetW, targetH);
      const outMime = file.type === "image/png" || file.type === "image/webp" ? "image/webp" : "image/jpeg";
      const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, outMime, quality));
      if (!blob || blob.size >= file.size) {
        return { file, width: origW, height: origH, compressed: false };
      }
      const ext = outMime === "image/webp" ? ".webp" : ".jpg";
      const baseName = file.name.replace(/\.[^.]+$/, "");
      const compressedFile = new File([blob], `${baseName}${ext}`, { type: outMime, lastModified: file.lastModified });
      return { file: compressedFile, width: targetW, height: targetH, compressed: true };
    } finally {
      URL.revokeObjectURL(imgUrl);
    }
  } catch {
    return { file, compressed: false };
  }
}
