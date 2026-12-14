import AsyncStorage from '@react-native-async-storage/async-storage';

import { readCursor, writeCursor } from './chatCursors';

const KEY = 'dating-coach.chat-cursors';

beforeEach(async () => {
  await AsyncStorage.clear();
});

describe('chat cursors', () => {
  it('returns null before anything is stored', async () => {
    expect(await readCursor('th1')).toBeNull();
  });

  it('round-trips a cursor per thread', async () => {
    await writeCursor('th1', 'm1');
    await writeCursor('th2', 'm9');
    await writeCursor('th1', 'm2');

    expect(await readCursor('th1')).toBe('m2');
    expect(await readCursor('th2')).toBe('m9');
    expect(await readCursor('th3')).toBeNull();
  });

  it('returns null for corrupt or non-object payloads', async () => {
    await AsyncStorage.setItem(KEY, 'not json');
    expect(await readCursor('th1')).toBeNull();

    await AsyncStorage.setItem(KEY, '[1,2]');
    expect(await readCursor('th1')).toBeNull();

    await AsyncStorage.setItem(KEY, '{"th1": 42}');
    expect(await readCursor('th1')).toBeNull();
  });

  it('ignores empty ids and keeps other threads intact', async () => {
    await writeCursor('th1', '');
    await writeCursor('th1', 'm1');
    await writeCursor('', 'm2');

    expect(await readCursor('th1')).toBe('m1');
    const stored = JSON.parse((await AsyncStorage.getItem(KEY)) ?? '{}');
    expect(stored).toEqual({ th1: 'm1' });
  });
});
