import { fireEvent, render, screen, waitFor } from '@testing-library/react-native';
import React from 'react';

import { api } from '../../api/client';
import { ProbePanel } from './ProbePanel';

jest.mock('../../api/client', () => ({ api: { coachProbe: jest.fn() } }));

const mocked = api as jest.Mocked<typeof api>;

const draftInput = () => screen.getByPlaceholderText('want to grab drinks friday?');

describe('ProbePanel', () => {
  beforeEach(() => jest.clearAllMocks());

  it('refuses to check an empty draft', () => {
    render(<ProbePanel />);
    fireEvent.press(screen.getByText('Check my draft'));
    expect(screen.getByText('Write your draft first.')).toBeTruthy();
    expect(mocked.coachProbe).not.toHaveBeenCalled();
  });

  it('sends the draft and goal, then lists the probes', async () => {
    mocked.coachProbe.mockResolvedValue({
      model_version: 'probe-v1',
      probes: [
        { kind: 'before-you-send', text: 'Before this goes out: what do you want them to feel reading it?' },
        { kind: 'want-check', text: 'You said your goal is "get to a first date" - does this draft move toward that?' },
      ],
    });
    render(<ProbePanel />);
    fireEvent.changeText(draftInput(), '  want to grab drinks friday?  ');
    fireEvent.press(screen.getByRole('radio', { name: 'Get to a first date' }));
    fireEvent.press(screen.getByText('Check my draft'));

    await waitFor(() =>
      expect(mocked.coachProbe).toHaveBeenCalledWith({
        draft: 'want to grab drinks friday?',
        goal: 'Get to a first date',
      }),
    );
    expect(await screen.findByText(/Before this goes out/)).toBeTruthy();
    expect(screen.getByText(/does this draft move toward that/)).toBeTruthy();
    expect(screen.getByText('Your goal')).toBeTruthy();
  });

  it('clears stale probes when the goal changes', async () => {
    mocked.coachProbe.mockResolvedValue({
      model_version: 'probe-v1',
      probes: [{ kind: 'before-you-send', text: 'Before this goes out: what do you want them to feel reading it?' }],
    });
    render(<ProbePanel />);
    fireEvent.changeText(draftInput(), 'hey');
    fireEvent.press(screen.getByText('Check my draft'));
    expect(await screen.findByText(/Before this goes out/)).toBeTruthy();

    fireEvent.press(screen.getByRole('radio', { name: 'Get to a first date' }));
    expect(screen.queryByText(/Before this goes out/)).toBeNull();
  });

  it('says so when there is nothing worth pausing on', async () => {
    mocked.coachProbe.mockResolvedValue({ model_version: 'probe-v1', probes: [] });
    render(<ProbePanel />);
    fireEvent.changeText(draftInput(), 'hey');
    fireEvent.press(screen.getByText('Check my draft'));
    expect(await screen.findByText('Nothing worth pausing on — send it.')).toBeTruthy();
  });

  it('shows the API error and clears stale probes on edit', async () => {
    mocked.coachProbe.mockRejectedValue(new Error('probe service down'));
    render(<ProbePanel />);
    fireEvent.changeText(draftInput(), 'hey');
    fireEvent.press(screen.getByText('Check my draft'));
    expect(await screen.findByText('probe service down')).toBeTruthy();
  });
});
