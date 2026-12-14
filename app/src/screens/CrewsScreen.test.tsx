import { fireEvent, render, screen, waitFor } from '@testing-library/react-native';
import React from 'react';

import { api } from '../api/client';
import CrewsScreen from './CrewsScreen';

jest.mock('@react-navigation/native', () => {
  const React = require('react');
  return { useFocusEffect: (effect: () => void) => React.useEffect(effect, [effect]) };
});

jest.mock('../api/client', () => ({
  api: {
    crewMe: jest.fn(),
    threads: jest.fn(),
    respondCrewInvite: jest.fn(),
    leaveCrew: jest.fn(),
    reportCrew: jest.fn(),
  },
}));

const mocked = api as jest.Mocked<typeof api>;
const navigation = { navigate: jest.fn() };
const props = { navigation, route: { key: 'Crew', name: 'Crew' } } as unknown as React.ComponentProps<
  typeof CrewsScreen
>;

const member = (name: string, status: 'invited' | 'active' = 'active') => ({
  user_id: name,
  display_name: name,
  coaching_goals: ['agency' as const],
  status,
  joined_at: null,
});

beforeEach(() => {
  jest.clearAllMocks();
  mocked.threads.mockResolvedValue([]);
});

describe('CrewsScreen', () => {
  it('shows the empty state when there are no crews or invites', async () => {
    mocked.crewMe.mockResolvedValue({ crews: [], pending_invites: [] });
    render(<CrewsScreen {...props} />);
    await screen.findByText('No crew yet');
  });

  it('answers an invite and reloads', async () => {
    mocked.crewMe
      .mockResolvedValueOnce({
        crews: [],
        pending_invites: [{ id: 'crew-1', invited_at: '2030-01-01T00:00:00Z' }],
      })
      .mockResolvedValue({ crews: [], pending_invites: [] });
    mocked.respondCrewInvite.mockResolvedValue({ status: 'active' });
    render(<CrewsScreen {...props} />);

    fireEvent.press(await screen.findByText('Join'));
    await waitFor(() => expect(mocked.respondCrewInvite).toHaveBeenCalledWith('crew-1', true));
    await screen.findByText('No crew yet');
  });

  it('renders members and opens the crew chat thread', async () => {
    mocked.crewMe.mockResolvedValue({
      crews: [
        {
          id: 'crew-9',
          status: 'active',
          member_status: 'active',
          members: [member('Ada'), member('Bo', 'invited')],
        },
      ],
      pending_invites: [],
    });
    mocked.threads.mockResolvedValue([
      {
        id: 'thread-7',
        kind: 'crew',
        crew_id: 'crew-9',
        status: 'active',
        last_message_at: '2030-01-01T00:00:00Z',
        counterpart_online: false,
      },
    ]);
    render(<CrewsScreen {...props} />);

    await screen.findByText('Ada');
    expect(screen.getByText('Bo')).toBeTruthy();
    fireEvent.press(screen.getByText('Open crew chat'));
    expect(navigation.navigate).toHaveBeenCalledWith('Chat', { threadID: 'thread-7', title: 'Your crew' });
  });

  it('submits a report with the typed reason', async () => {
    mocked.crewMe.mockResolvedValue({
      crews: [
        {
          id: 'crew-9',
          status: 'active',
          member_status: 'active',
          members: [member('Ada')],
        },
      ],
      pending_invites: [],
    });
    mocked.reportCrew.mockResolvedValue({
      id: 'r1',
      crew_id: 'crew-9',
      reporter_id: 'me',
      reason: 'spam in chat',
      status: 'open',
      created_at: '2030-01-01T00:00:00Z',
      crew_status: 'paused',
    });
    render(<CrewsScreen {...props} />);

    fireEvent.press(await screen.findByText('Report a concern'));
    fireEvent.changeText(screen.getByLabelText(/What happened/), 'spam in chat');
    fireEvent.press(screen.getByText('Send report'));
    await waitFor(() => expect(mocked.reportCrew).toHaveBeenCalledWith('crew-9', 'spam in chat'));
    await screen.findByText(/Report sent/);
  });
});
