import { describe, expect, it, vi } from "vitest";
import { randomBytes } from "./crypto";
import { FILE_V2_PLAIN_CHUNK_BYTES, decryptFileV2ToBytes, fileV2ChunkCount } from "./file-transfer-v2";
import {
  computeTransferPercent,
  uploadFileV3Resumable,
  wrapStreamWithDownloadProgress,
} from "./file-transfer-v3";

describe("Resumable File Transfer v3 and progress reporting (Kanban 9400c21e)", () => {
  it("skips slicing and encrypting already-received chunks on resume and decrypts cleanly end-to-end", async () => {
    const size = FILE_V2_PLAIN_CHUNK_BYTES + 1234;
    const data = new Uint8Array(size);
    for (let i = 0; i < size; i++) data[i] = i & 0xff;
    const blob = new Blob([data]);
    const fileKey = randomBytes(32);
    const fileId = "11111111-1111-4111-8111-111111111111";

    // First attempt: upload chunk 0, simulate network drop on chunk 1.
    const uploadedPackets = new Map<number, Uint8Array>();
    await expect(
      uploadFileV3Resumable(blob, fileKey, fileId, new Set(), async (chunkIndex, packet) => {
        if (chunkIndex === 1) throw new Error("simulated network drop");
        uploadedPackets.set(chunkIndex, new Uint8Array(packet));
      }),
    ).rejects.toThrow("simulated network drop");
    expect(Array.from(uploadedPackets.keys())).toEqual([0]);

    // Resume attempt: chunk 0 is already received -> MUST NOT even slice chunk 0!
    const sliceSpy = vi.spyOn(blob, "slice");
    const sentIndices: number[] = [];
    const progressMarks: number[] = [];
    await uploadFileV3Resumable(
      blob,
      fileKey,
      fileId,
      new Set([0]),
      async (chunkIndex, packet) => {
        sentIndices.push(chunkIndex);
        uploadedPackets.set(chunkIndex, new Uint8Array(packet));
      },
      (loaded, total) => {
        progressMarks.push(computeTransferPercent(loaded, total));
      },
    );

    expect(sentIndices).toEqual([1]);
    expect(sliceSpy).toHaveBeenCalledTimes(1); // Only chunk 1 was sliced & encrypted!
    expect(progressMarks[0]).toBeGreaterThan(90);
    expect(progressMarks[progressMarks.length - 1]).toBe(100);

    // Reassemble server blob (chunk0 || chunk1) and verify full AEAD decryption matches original bytes!
    const p0 = uploadedPackets.get(0)!;
    const p1 = uploadedPackets.get(1)!;
    const stream = new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(p0);
        c.enqueue(p1);
        c.close();
      },
    });
    const decrypted = await decryptFileV2ToBytes(
      stream,
      fileKey,
      {
        fileId,
        fileSize: size,
        chunkCount: fileV2ChunkCount(size),
        chunkSize: FILE_V2_PLAIN_CHUNK_BYTES,
      },
      size + 1024,
    );
    expect(decrypted.length).toBe(size);
    expect(decrypted[0]).toBe(data[0]);
    expect(decrypted[FILE_V2_PLAIN_CHUNK_BYTES]).toBe(data[FILE_V2_PLAIN_CHUNK_BYTES]);
    expect(decrypted[size - 1]).toBe(data[size - 1]);
  });

  it("handles computeTransferPercent edge cases safely", () => {
    expect(computeTransferPercent(0, 0)).toBe(0);
    expect(computeTransferPercent(10, 0)).toBe(100);
    expect(computeTransferPercent(150, 100)).toBe(100);
    expect(computeTransferPercent(-5, 100)).toBe(0);
    expect(computeTransferPercent(50, 100)).toBe(50);
  });

  it("reports download progress across ReadableStream chunks up to 100%", async () => {
    const chunks = [new Uint8Array(50), new Uint8Array(50)];
    const src = new ReadableStream<Uint8Array>({
      start(controller) {
        for (const c of chunks) controller.enqueue(c);
        controller.close();
      },
    });
    const seen: number[] = [];
    const wrapped = wrapStreamWithDownloadProgress(src, 100, (_loaded, _total, pct) => {
      seen.push(pct);
    });
    const reader = wrapped.getReader();
    while (!(await reader.read()).done) {}
    expect(seen).toContain(50);
    expect(seen[seen.length - 1]).toBe(100);
  });
});
