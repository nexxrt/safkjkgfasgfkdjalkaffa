import { describe, expect, it } from "vitest";
import { randomBytes } from "./crypto";
import { FILE_V2_PLAIN_CHUNK_BYTES } from "./file-transfer-v2";
import {
  computeTransferPercent,
  uploadFileV3Resumable,
  wrapStreamWithDownloadProgress,
} from "./file-transfer-v3";

describe("Resumable File Transfer v3 and progress reporting (Kanban 9400c21e)", () => {
  it("skips already received chunks on resume and emits accurate progress", async () => {
    const size = FILE_V2_PLAIN_CHUNK_BYTES + 1234;
    const data = new Uint8Array(size);
    data.fill(42);
    const blob = new Blob([data]);
    const fileKey = randomBytes(32);

    const sentIndices: number[] = [];
    const progressMarks: number[] = [];
    await uploadFileV3Resumable(
      blob,
      fileKey,
      "11111111-1111-4111-8111-111111111111",
      new Set([0]), // chunk 0 already uploaded before network drop!
      async (chunkIndex) => {
        sentIndices.push(chunkIndex);
      },
      (loaded, total) => {
        progressMarks.push(computeTransferPercent(loaded, total));
      },
    );

    expect(sentIndices).toEqual([1]);
    expect(progressMarks[0]).toBeGreaterThan(90);
    expect(progressMarks[progressMarks.length - 1]).toBe(100);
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
