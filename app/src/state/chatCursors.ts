import AsyncStorage from '@react-native-async-storage/async-storage';

const STORAGE_KEY = 'dating-coach.chat-cursors';

/** threadID -> newest chat_messages id the client has applied. */
type CursorMap = Record<string, string>;

async function readMap(): Promise<CursorMap> {
  try {
    const raw = await AsyncStorage.getItem(STORAGE_KEY);
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return {};
    return parsed as CursorMap;
  } catch {
    return {};
  }
}

/**
 * The resume cursor for a thread: the newest message id the client applied,
 * sent as ?since= on the next socket join so the server only returns what
 * arrived after it. Null on first open or unreadable storage.
 */
export async function readCursor(threadID: string): Promise<string | null> {
  const id = (await readMap())[threadID];
  return typeof id === 'string' && id !== '' ? id : null;
}

/**
 * Records the newest message id applied for a thread. A cursor that cannot
 * persist only costs a snapshot on the next join, so write failures are
 * swallowed; entries are never removed (a stale cursor resolves to a
 * snapshot server-side, and ids carry no content).
 */
export async function writeCursor(threadID: string, messageID: string): Promise<void> {
  if (!threadID || !messageID) return;
  const cursors = await readMap();
  if (cursors[threadID] === messageID) return;
  cursors[threadID] = messageID;
  try {
    await AsyncStorage.setItem(STORAGE_KEY, JSON.stringify(cursors));
  } catch {
    // best effort
  }
}
