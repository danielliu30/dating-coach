import { fireEvent, render, screen } from '@testing-library/react-native';
import React from 'react';

import { api } from '../api/client';
import type { AppNotification } from '../api/types';
import NotificationsScreen from './NotificationsScreen';

jest.mock('@react-navigation/native', () => {
  const React = require('react');
  return { useFocusEffect: (effect: () => void) => React.useEffect(effect, [effect]) };
});

jest.mock('../api/client', () => ({ api: { notifications: jest.fn() } }));

const mocked = api as jest.Mocked<typeof api>;
const tabNavigate = jest.fn();
const navigation = {
  navigate: jest.fn(),
  getParent: () => ({ navigate: tabNavigate }),
};
const props = { navigation, route: { key: 'Notifications', name: 'Notifications' } } as unknown as React.ComponentProps<
  typeof NotificationsScreen
>;

function item(overrides: Partial<AppNotification>): AppNotification {
  return {
    id: 'n1',
    kind: 'analysis_ready',
    payload: {},
    sent_at: null,
    created_at: '2030-01-01T00:00:00Z',
    ...overrides,
  };
}

beforeEach(() => {
  jest.clearAllMocks();
});

describe('NotificationsScreen', () => {
  it('shows the empty state when there is nothing', async () => {
    mocked.notifications.mockResolvedValue([]);
    render(<NotificationsScreen {...props} />);
    expect(await screen.findByText('Nothing yet')).toBeTruthy();
  });

  it('renders each kind with its own copy', async () => {
    mocked.notifications.mockResolvedValue([
      item({ id: 'n1', kind: 'analysis_ready', payload: { analysis_id: 'a1', conversation_id: 'c1' } }),
      item({ id: 'n2', kind: 'crew_checkin', payload: { prompt: 'Send one opener today' } }),
      item({ id: 'n3', kind: 'mystery_ping', payload: {} }),
    ]);
    render(<NotificationsScreen {...props} />);

    expect(await screen.findByText('Your analysis is ready')).toBeTruthy();
    expect(screen.getByText("This week's rep: Send one opener today")).toBeTruthy();
    expect(screen.getByText('mystery ping')).toBeTruthy();
  });

  it('tapping an analysis notification deep-links to its result', async () => {
    mocked.notifications.mockResolvedValue([
      item({ id: 'n1', kind: 'analysis_ready', payload: { analysis_id: 'a1', conversation_id: 'c1' } }),
    ]);
    render(<NotificationsScreen {...props} />);

    fireEvent.press(await screen.findByText('Your analysis is ready'));
    expect(tabNavigate).toHaveBeenCalledWith('Analyse', {
      screen: 'Result',
      params: { analysisID: 'a1', conversationID: 'c1' },
    });
  });

  it('a notification without a destination is not tappable', async () => {
    mocked.notifications.mockResolvedValue([
      item({ id: 'n1', kind: 'analysis_failed', payload: {} }),
    ]);
    render(<NotificationsScreen {...props} />);

    await screen.findByText("Analysis didn't finish");
    expect(tabNavigate).not.toHaveBeenCalled();
    expect(navigation.navigate).not.toHaveBeenCalled();
  });
});
