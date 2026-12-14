import { wsURL } from '../config';
import { ApiError, api } from './client';
import { ChatSocket } from './socket';
import type { ChatEvent } from './types';

jest.mock('./client', () => ({
  ApiError: jest.requireActual<typeof import('./client')>('./client').ApiError,
  api: { renewSession: jest.fn(), wsTicket: jest.fn(), threadMessages: jest.fn() },
}));

const renewSession = api.renewSession as jest.MockedFunction<typeof api.renewSession>;
const wsTicket = api.wsTicket as jest.MockedFunction<typeof api.wsTicket>;
const threadMessages = api.threadMessages as jest.MockedFunction<typeof api.threadMessages>;

/** Stand-in for the browser WebSocket that lets a test drive open/message/close by hand. */
class FakeSocket {
  static instances: FakeSocket[] = [];
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSING = 2;
  static readonly CLOSED = 3;

  readyState = FakeSocket.CONNECTING;
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: string }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: (() => void) | null = null;
  send = jest.fn();
  close = jest.fn(() => {
    this.readyState = FakeSocket.CLOSED;
  });

  constructor(readonly url: string) {
    FakeSocket.instances.push(this);
  }

  open() {
    this.readyState = FakeSocket.OPEN;
    this.onopen?.();
  }

  /** Simulates the server closing the connection; `opened` sockets must call open() first. */
  serverClose(code = 1006) {
    this.readyState = FakeSocket.CLOSED;
    this.onclose?.({ code });
  }

  receive(event: ChatEvent) {
    this.onmessage?.({ data: JSON.stringify(event) });
  }
}

const latest = () => {
  const socket = FakeSocket.instances.at(-1);
  if (!socket) throw new Error('no socket was created');
  return socket;
};

/** Lets the async reconnect scheduling (which awaits a renewal) settle. */
const flush = async () => {
  for (let i = 0; i < 5; i += 1) await Promise.resolve();
};

beforeEach(() => {
  jest.useFakeTimers();
  FakeSocket.instances = [];
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket;
  renewSession.mockResolvedValue('renewed');
  wsTicket.mockResolvedValue('tkt');
  threadMessages.mockReset();
  threadMessages.mockResolvedValue([]);
});

afterEach(() => {
  jest.useRealTimers();
});

describe('ChatSocket', () => {
  it('connects to the thread URL with the current token and reports status', async () => {
    const onStatus = jest.fn();
    const socket = new ChatSocket('t1', () => 'tok', { onEvent: jest.fn(), onStatus });

    socket.connect();
    await flush();

    expect(latest().url).toBe(wsURL('/chat/threads/t1/ws', 'tkt'));
    expect(onStatus).toHaveBeenLastCalledWith('connecting');
    latest().open();
    expect(onStatus).toHaveBeenLastCalledWith('open');
  });

  it('reports closed and does not open a socket without a token', async () => {
    const onStatus = jest.fn();
    new ChatSocket('t1', () => null, { onEvent: jest.fn(), onStatus }).connect();
    await flush();

    expect(FakeSocket.instances).toHaveLength(0);
    expect(onStatus).toHaveBeenCalledWith('closed');
  });

  it('forwards parsed events and ignores malformed frames', async () => {
    const onEvent = jest.fn();
    new ChatSocket('t1', () => 'tok', { onEvent }).connect();
    await flush();
    latest().open();

    latest().receive({ type: 'typing', typing: true });
    latest().onmessage?.({ data: 'not json' });

    expect(onEvent).toHaveBeenCalledTimes(1);
    expect(onEvent).toHaveBeenCalledWith({ type: 'typing', typing: true });
  });

  it('backs off linearly, capped at 10s, and resets attempts once a connection opens', async () => {
    const socket = new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() });
    socket.connect();
    await flush();

    for (let attempt = 1; attempt <= 12; attempt += 1) {
      latest().serverClose();
      await flush();
      const expected = Math.min(1000 * attempt, 10_000);
      jest.advanceTimersByTime(expected - 1);
      await flush();
      expect(FakeSocket.instances).toHaveLength(attempt);
      jest.advanceTimersByTime(1);
      await flush();
      expect(FakeSocket.instances).toHaveLength(attempt + 1);
    }

    // Opening resets the counter: the next retry is back to 1s.
    latest().open();
    latest().serverClose();
    await flush();
    const before = FakeSocket.instances.length;
    jest.advanceTimersByTime(999);
    await flush();
    expect(FakeSocket.instances).toHaveLength(before);
    jest.advanceTimersByTime(1);
    await flush();
    expect(FakeSocket.instances).toHaveLength(before + 1);
  });

  it('renews the session before retrying when the handshake never opened', async () => {
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }).connect();
    await flush();

    latest().serverClose();
    await flush();
    expect(renewSession).toHaveBeenCalledTimes(1);
    jest.advanceTimersByTime(1000);
    await flush();
    expect(FakeSocket.instances).toHaveLength(2);
  });

  it('spaces renewals every 6 unopened failures', async () => {
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }).connect();
    await flush();

    for (let failure = 1; failure <= 13; failure += 1) {
      latest().serverClose();
      await flush();
      jest.advanceTimersByTime(10_000);
      await flush();
    }
    // Failures 1, 7 and 13 are due for renewal.
    expect(renewSession).toHaveBeenCalledTimes(3);
  });

  it('close code 1008 forces a renewal even after the socket had opened', async () => {
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }).connect();
    await flush();
    latest().open();

    latest().serverClose(1008);
    await flush();
    expect(renewSession).toHaveBeenCalledTimes(1);

    // And again straight away: refused closes are not subject to the spacing.
    jest.advanceTimersByTime(1000);
    await flush();
    latest().open();
    latest().serverClose(1008);
    await flush();
    expect(renewSession).toHaveBeenCalledTimes(2);
  });

  it('stops retrying when the renewal is rejected', async () => {
    renewSession.mockResolvedValue('rejected');
    const onStatus = jest.fn();
    const socket = new ChatSocket('t1', () => 'tok', { onEvent: jest.fn(), onStatus });
    socket.connect();
    await flush();

    latest().serverClose();
    await flush();
    jest.advanceTimersByTime(60_000);
    await flush();

    expect(FakeSocket.instances).toHaveLength(1);
    socket.send('late');
    expect(latest().send).not.toHaveBeenCalled();
  });

  it('retries with backoff when the renewal was merely unavailable', async () => {
    renewSession.mockResolvedValue('unavailable');
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }).connect();
    await flush();

    latest().serverClose();
    await flush();
    jest.advanceTimersByTime(1000);
    await flush();
    expect(FakeSocket.instances).toHaveLength(2);
  });

  it('queues messages while down and replays them on reconnect, dropping typing events', async () => {
    const socket = new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() });
    socket.connect();
    await flush();
    latest().open();
    latest().serverClose();
    await flush();

    socket.send('hello');
    socket.typing(true);
    socket.send('again');

    jest.advanceTimersByTime(1000);
    await flush();
    const reconnected = latest();
    expect(reconnected.send).not.toHaveBeenCalled();
    reconnected.open();

    expect(reconnected.send.mock.calls.map(([frame]) => JSON.parse(String(frame)))).toEqual([
      { type: 'message', body: 'hello' },
      { type: 'message', body: 'again' },
    ]);
  });

  it('does not replay a flushed send the server rejected when it reconnects again', async () => {
    const onEvent = jest.fn();
    const socket = new ChatSocket('t1', () => 'tok', { onEvent });
    socket.connect();
    await flush();
    latest().open();
    latest().serverClose();
    await flush();

    socket.send('into a closed thread', 'c1');
    jest.advanceTimersByTime(1000);
    await flush();
    const flushed = latest();
    flushed.open();
    expect(flushed.send).toHaveBeenCalledTimes(1);

    flushed.receive({ type: 'error', client_id: 'c1', body: 'thread is closed' });
    expect(onEvent).toHaveBeenCalledWith({ type: 'error', client_id: 'c1', body: 'thread is closed' });

    flushed.serverClose();
    await flush();
    jest.advanceTimersByTime(1000);
    await flush();
    const again = latest();
    expect(again).not.toBe(flushed);
    again.open();
    expect(again.send).not.toHaveBeenCalled();
  });

  it("puts the caller's client id on the message frame and keeps it through the outbox", async () => {
    const socket = new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() });
    socket.connect();
    await flush();
    latest().open();
    socket.send('hi', 'c1');
    expect(JSON.parse(String(latest().send.mock.calls[0][0]))).toEqual({ type: 'message', body: 'hi', client_id: 'c1' });

    latest().serverClose();
    await flush();
    socket.send('later', 'c2');
    jest.advanceTimersByTime(1000);
    await flush();
    latest().open();
    expect(JSON.parse(String(latest().send.mock.calls[0][0]))).toEqual({ type: 'message', body: 'later', client_id: 'c2' });
  });

  it('sends immediately while open', async () => {
    const socket = new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() });
    socket.connect();
    await flush();
    latest().open();

    socket.send('hi');
    socket.typing(false);

    expect(latest().send.mock.calls.map(([frame]) => JSON.parse(String(frame)))).toEqual([
      { type: 'message', body: 'hi' },
      { type: 'typing', typing: false },
    ]);
  });

  it('close() cancels the pending retry, empties the outbox and never reconnects', async () => {
    const socket = new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() });
    socket.connect();
    await flush();
    latest().open();
    latest().serverClose();
    await flush();
    socket.send('lost');

    socket.close();
    jest.advanceTimersByTime(60_000);
    await flush();
    expect(FakeSocket.instances).toHaveLength(1);

    socket.connect();
    await flush();
    expect(FakeSocket.instances).toHaveLength(1);
  });

  it('mints a fresh ticket per attempt and never puts the token in the URL', async () => {
    wsTicket.mockResolvedValueOnce('first').mockResolvedValueOnce('second');
    new ChatSocket('t1', () => 'secret-token', { onEvent: jest.fn() }).connect();
    await flush();
    latest().open();
    latest().serverClose();
    await flush();
    jest.advanceTimersByTime(1000);
    await flush();

    expect(FakeSocket.instances.map((s) => s.url)).toEqual([
      wsURL('/chat/threads/t1/ws', 'first'),
      wsURL('/chat/threads/t1/ws', 'second'),
    ]);
    expect(FakeSocket.instances.some((s) => s.url.includes('secret-token'))).toBe(false);
  });

  it('backs off and retries when the ticket cannot be minted', async () => {
    const onStatus = jest.fn();
    wsTicket.mockRejectedValueOnce(new Error('offline'));
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn(), onStatus }).connect();
    await flush();

    expect(FakeSocket.instances).toHaveLength(0);
    expect(onStatus).toHaveBeenLastCalledWith('closed');
    jest.advanceTimersByTime(1000);
    await flush();
    expect(latest().url).toBe(wsURL('/chat/threads/t1/ws', 'tkt'));
  });

  it('close() while a ticket is in flight opens no socket', async () => {
    let resolve: (t: string) => void = () => {};
    wsTicket.mockReturnValueOnce(new Promise((r) => (resolve = r)));
    const socket = new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() });
    socket.connect();
    socket.close();
    resolve('late');
    await flush();
    expect(FakeSocket.instances).toHaveLength(0);
  });

  it.each([404, 410])('stops retrying when the thread probe answers %i after an unopened failure', async (status) => {
    threadMessages.mockRejectedValue(new ApiError(status, 'not found'));
    const onStatus = jest.fn();
    const socket = new ChatSocket('t1', () => 'tok', { onEvent: jest.fn(), onStatus });
    socket.connect();
    await flush();

    latest().serverClose();
    await flush();
    jest.advanceTimersByTime(60_000);
    await flush();

    expect(threadMessages).toHaveBeenCalledWith('t1', 1, { renew: false });
    expect(FakeSocket.instances).toHaveLength(1);
    expect(onStatus).toHaveBeenLastCalledWith('closed');
    socket.connect();
    await flush();
    expect(FakeSocket.instances).toHaveLength(1);
  });

  it('rejects queued and later messages once the thread is gone', async () => {
    threadMessages.mockRejectedValue(new ApiError(404, 'not found'));
    const onEvent = jest.fn();
    const socket = new ChatSocket('t1', () => 'tok', { onEvent });
    socket.connect();
    await flush();
    socket.send('queued', 'c1');

    latest().serverClose();
    await flush();
    socket.send('after', 'c2');

    expect(onEvent.mock.calls.map(([event]) => event)).toEqual([
      { type: 'error', body: 'chat is no longer available', client_id: 'c1' },
      { type: 'error', body: 'chat is no longer available', client_id: 'c2' },
    ]);
  });

  it('close() by the caller drops queued messages without rejecting them', async () => {
    const onEvent = jest.fn();
    const socket = new ChatSocket('t1', () => 'tok', { onEvent });
    socket.connect();
    await flush();
    socket.send('queued', 'c1');

    socket.close();
    socket.send('after', 'c2');

    expect(onEvent).not.toHaveBeenCalled();
  });

  it.each([
    ['a 500', new ApiError(500, 'boom')],
    ['a 403', new ApiError(403, 'not allowed')],
    ['a network error', new TypeError('Failed to fetch')],
  ])('keeps retrying when the thread probe fails with %s', async (_, error) => {
    threadMessages.mockRejectedValue(error);
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }).connect();
    await flush();

    latest().serverClose();
    await flush();
    jest.advanceTimersByTime(1000);
    await flush();
    expect(FakeSocket.instances).toHaveLength(2);
  });

  it('probes the thread only on attempts due a renewal', async () => {
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }).connect();
    await flush();

    for (let attempt = 1; attempt <= 6; attempt += 1) {
      latest().serverClose();
      await flush();
      jest.advanceTimersByTime(10_000);
      await flush();
    }
    expect(threadMessages).toHaveBeenCalledTimes(1);

    latest().serverClose();
    await flush();
    expect(threadMessages).toHaveBeenCalledTimes(2);
  });

  it('does not probe the thread when an opened socket drops', async () => {
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }).connect();
    await flush();
    latest().open();

    latest().serverClose();
    await flush();
    jest.advanceTimersByTime(1000);
    await flush();

    expect(threadMessages).not.toHaveBeenCalled();
    expect(FakeSocket.instances).toHaveLength(2);
  });

  it('gives up after 30 consecutive attempts that never open', async () => {
    const onStatus = jest.fn();
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn(), onStatus }).connect();
    await flush();

    for (let attempt = 1; attempt <= 30; attempt += 1) {
      latest().serverClose();
      await flush();
      jest.advanceTimersByTime(10_000);
      await flush();
    }
    expect(FakeSocket.instances).toHaveLength(31);

    latest().serverClose();
    await flush();
    jest.advanceTimersByTime(60_000);
    await flush();
    expect(FakeSocket.instances).toHaveLength(31);
    expect(onStatus).toHaveBeenLastCalledWith('closed');
  });

  it('gives up after 30 consecutive ticket failures and rejects queued sends', async () => {
    wsTicket.mockRejectedValue(new TypeError('Failed to fetch'));
    const onEvent = jest.fn();
    const socket = new ChatSocket('t1', () => 'tok', { onEvent });
    socket.connect();
    await flush();
    socket.send('queued', 'c1');

    for (let attempt = 1; attempt <= 31; attempt += 1) {
      jest.advanceTimersByTime(10_000);
      await flush();
    }
    expect(wsTicket).toHaveBeenCalledTimes(31);
    expect(onEvent).toHaveBeenCalledWith({ type: 'error', body: 'chat is no longer available', client_id: 'c1' });

    jest.advanceTimersByTime(60_000);
    await flush();
    expect(wsTicket).toHaveBeenCalledTimes(31);
    expect(FakeSocket.instances).toHaveLength(0);
  });

  it('an opened connection resets the attempt cap', async () => {
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }).connect();
    await flush();

    for (let attempt = 1; attempt <= 29; attempt += 1) {
      latest().serverClose();
      await flush();
      jest.advanceTimersByTime(10_000);
      await flush();
    }
    latest().open();
    for (let attempt = 1; attempt <= 5; attempt += 1) {
      latest().serverClose();
      await flush();
      jest.advanceTimersByTime(10_000);
      await flush();
    }
    expect(FakeSocket.instances).toHaveLength(35);
  });

  it('an error event closes the underlying socket', async () => {
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }).connect();
    await flush();
    latest().onerror?.();
    expect(latest().close).toHaveBeenCalled();
  });

  it('sends the stored cursor as ?since= on the upgrade URL', async () => {
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }, async () => 'm9').connect();
    await flush();

    expect(latest().url).toBe(wsURL('/chat/threads/t1/ws', 'tkt', 'm9'));
  });

  it('joins without since when the cursor lookup fails or is empty', async () => {
    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }, async () => {
      throw new Error('storage down');
    }).connect();
    await flush();
    expect(latest().url).toBe(wsURL('/chat/threads/t1/ws', 'tkt'));

    new ChatSocket('t1', () => 'tok', { onEvent: jest.fn() }, async () => null).connect();
    await flush();
    expect(latest().url).toBe(wsURL('/chat/threads/t1/ws', 'tkt'));
  });
});
