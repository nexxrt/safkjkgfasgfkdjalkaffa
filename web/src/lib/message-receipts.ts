export interface ReceiptGroupCandidate {
  seq: number;
  sender_user_id: string;
  created_at: number;
  reply_to?: string;
}

function localDayKey(unixSec: number): string {
  const d = new Date(unixSec * 1000);
  return `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;
}

export function isMessageGroupedWithPrev(
  prev: ReceiptGroupCandidate | null | undefined,
  cur: ReceiptGroupCandidate,
): boolean {
  if (!prev) return false;
  if (localDayKey(prev.created_at) !== localDayKey(cur.created_at)) return false;
  if (prev.sender_user_id !== cur.sender_user_id) return false;
  if (cur.reply_to) return false;
  return cur.created_at - prev.created_at < 300;
}

/**
 * Returns the highest committed seq across a non-grouped sender message and any
 * immediately following grouped messages so the single receipt badge next to the
 * group header timestamp reflects the full group's read state without repeating
 * left-gutter checkmarks on every subsequent grouped message.
 */
export function computeGroupReceiptSeq(
  messages: readonly ReceiptGroupCandidate[],
  headerIndex: number,
): number {
  const header = messages[headerIndex];
  if (!header || header.seq <= 0) return 0;

  let maxSeq = header.seq;
  let prev = header;
  for (let i = headerIndex + 1; i < messages.length; i += 1) {
    const next = messages[i];
    if (!isMessageGroupedWithPrev(prev, next)) break;
    if (next.seq > maxSeq) maxSeq = next.seq;
    prev = next;
  }
  return maxSeq;
}
