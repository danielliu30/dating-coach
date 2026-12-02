import { act, fireEvent, render, screen, waitFor } from '@testing-library/react-native';
import React from 'react';

import { api } from '../api/client';
import type { AnalysisResult } from '../api/types';
import { useAuth } from '../state/auth';
import AnalysisHistoryScreen from './AnalysisHistoryScreen';
import AnalysisResultScreen from './AnalysisResultScreen';

jest.mock('@react-navigation/native', () => {
  const React = require('react');
  return { useFocusEffect: (effect: () => void) => React.useEffect(effect, [effect]) };
});

jest.mock('../api/client', () => ({
  api: {
    conversations: jest.fn(),
    latestResult: jest.fn(),
    analysisResult: jest.fn(),
    reanalyzeConversation: jest.fn(),
    labelConversation: jest.fn(),
    conversationMessages: jest.fn(),
    imageAnalyses: jest.fn(),
  },
}));
jest.mock('../config', () => ({ PROFILE_SCORE_UI_ENABLED: true }));
jest.mock('../state/auth', () => ({ useAuth: jest.fn() }));

const mocked = api as jest.Mocked<typeof api>;
const accountNavigate = jest.fn();
const navigation = { navigate: jest.fn(), getParent: () => ({ navigate: accountNavigate }) };

/** Analysis fixture; defaults to a completed result with one scored segment. */
const resultFixture = (overrides: Partial<AnalysisResult> = {}): AnalysisResult => ({
  id: 'a1',
  conversation_id: 'conv1',
  status: 'succeeded',
  model_version: 'v1.2',
  segments: [
    { start_position: 0, end_position: 2, engagement_score: 0.8, label: 'engaging', comment: 'Strong opener.' },
  ],
  overall: {
    engagement_score: 0.72,
    summary: 'Warm and curious.',
    strengths: ['Asked a real question'],
    improvements: ['Shorter replies'],
  },
  created_at: '2030-01-01T00:00:00Z',
  ...overrides,
});

describe('AnalysisHistoryScreen', () => {
  const props = { navigation, route: { key: 'History', name: 'History' } } as unknown as React.ComponentProps<
    typeof AnalysisHistoryScreen
  >;

  beforeEach(() => {
    mocked.imageAnalyses.mockResolvedValue([]);
  });

  // The SectionList render sits near jest's 5s cap on CI runners.
  const HISTORY_TIMEOUT = 20_000;

  it('opens a conversation via latestResult and navigates to Result', async () => {
    mocked.conversations.mockResolvedValue([
      { id: 'conv1', title: 'Sourdough', platform: 'hinge', match_name: 'Sam', created_at: '2030-01-01T00:00:00Z' },
      { id: 'conv2', title: '', platform: 'bumble', match_name: '', created_at: '2030-01-02T00:00:00Z' },
    ]);
    mocked.latestResult.mockResolvedValue(resultFixture({ id: 'a9' }));
    render(<AnalysisHistoryScreen {...props} />);

    await screen.findByText('Sourdough');
    expect(screen.getByText('Untitled conversation')).toBeTruthy();
    expect(screen.getByText('With Sam')).toBeTruthy();
    expect(screen.getByText('No name given')).toBeTruthy();

    fireEvent.press(screen.getByText('Sourdough'));
    await waitFor(() =>
      expect(navigation.navigate).toHaveBeenCalledWith('Result', { analysisID: 'a9', conversationID: 'conv1' }),
    );
    expect(mocked.latestResult).toHaveBeenCalledWith('conv1');
  }, HISTORY_TIMEOUT);

  it('empty-state action navigates to Submit', async () => {
    mocked.conversations.mockResolvedValue([]);
    render(<AnalysisHistoryScreen {...props} />);
    fireEvent.press(await screen.findByText('Analyse a conversation'));
    expect(navigation.navigate).toHaveBeenCalledWith('Submit');
  }, HISTORY_TIMEOUT);

  it('renders the load error', async () => {
    mocked.conversations.mockRejectedValue(new Error('history offline'));
    render(<AnalysisHistoryScreen {...props} />);
    await screen.findByText('history offline');
  }, HISTORY_TIMEOUT);

  it('lists photo analyses under their own section and opens PhotoResult', async () => {
    mocked.conversations.mockResolvedValue([
      { id: 'conv1', title: 'Sourdough', platform: 'hinge', match_name: 'Sam', created_at: '2030-01-01T00:00:00Z' },
    ]);
    mocked.imageAnalyses.mockResolvedValue([
      {
        id: 'ia1',
        created_at: '2030-01-01T00:00:00Z',
        preferences: 'someone kind',
        image_count: 3,
        summary: 'A solid set.',
        model_version: 'img-v1',
      },
    ]);
    render(<AnalysisHistoryScreen {...props} />);

    await screen.findByText('Photo feedback');
    expect(screen.getByText('Conversations')).toBeTruthy();
    expect(screen.queryByText('Nothing analysed yet')).toBeNull();

    fireEvent.press(screen.getByText('A solid set.'));
    expect(navigation.navigate).toHaveBeenCalledWith('PhotoResult', { imageAnalysisID: 'ia1' });
  }, HISTORY_TIMEOUT);
});

describe('AnalysisResultScreen', () => {
  const props = {
    navigation,
    route: { key: 'Result', name: 'Result', params: { analysisID: 'a1', conversationID: 'conv1' } },
  } as unknown as React.ComponentProps<typeof AnalysisResultScreen>;

  beforeEach(() => {
    jest.useFakeTimers();
    accountNavigate.mockClear();
    jest.mocked(useAuth).mockReturnValue({ user: { role: 'user' } } as ReturnType<typeof useAuth>);
  });
  afterEach(() => jest.useRealTimers());

  const flush = () => act(async () => {});

  it('links completed feedback to the private score for clients only', async () => {
    mocked.analysisResult.mockResolvedValue(resultFixture());
    const { rerender } = render(<AnalysisResultScreen {...props} />);
    await flush();

    fireEvent.press(screen.getByRole('button', { name: 'View my profile score' }));
    expect(accountNavigate).toHaveBeenCalledWith('Account');

    jest.mocked(useAuth).mockReturnValue({ user: { role: 'admin' } } as ReturnType<typeof useAuth>);
    rerender(<AnalysisResultScreen {...props} />);
    expect(screen.queryByRole('button', { name: 'View my profile score' })).toBeNull();
  });

  it('renders the completed result', async () => {
    mocked.analysisResult.mockResolvedValue(resultFixture());
    render(<AnalysisResultScreen {...props} />);
    await flush();

    expect(mocked.analysisResult).toHaveBeenCalledWith('a1');
    expect(screen.getByText('72')).toBeTruthy();
    expect(screen.getByText('Engaging')).toBeTruthy();
    expect(screen.getByText('Warm and curious.')).toBeTruthy();
    expect(screen.getByText('Asked a real question')).toBeTruthy();
    expect(screen.getByText('model v1.2')).toBeTruthy();
    expect(screen.getByText('Messages 1–3')).toBeTruthy();
    expect(screen.queryByText('A pattern we noticed')).toBeNull();
    expect(screen.queryByText('Worth asking yourself')).toBeNull();
    expect(screen.queryByText('Your goals')).toBeNull();
  });

  it('renders a score and comment for each coaching goal the analyzer scored', async () => {
    mocked.analysisResult.mockResolvedValue(
      resultFixture({
        overall: {
          ...resultFixture().overall!,
          goal_scores: [
            { goal: 'agency', score: 0.4, comment: 'You sent most of the messages here.' },
            { goal: 'feedback', score: 0.81, comment: 'Message 2 drew a long reply.' },
          ],
        },
      }),
    );
    render(<AnalysisResultScreen {...props} />);
    await flush();

    // Goal scores sit behind the collapsed "More takeaways" section.
    fireEvent.press(screen.getByLabelText('More takeaways'));
    await flush();

    expect(screen.getByText('Your goals')).toBeTruthy();
    expect(screen.getByText('Agency')).toBeTruthy();
    expect(screen.getByText('40%')).toBeTruthy();
    expect(screen.getByText('You sent most of the messages here.')).toBeTruthy();
    expect(screen.getByText('Reading feedback')).toBeTruthy();
    expect(screen.getByText('81%')).toBeTruthy();
    expect(screen.getByText('Message 2 drew a long reply.')).toBeTruthy();
  });

  it('renders patterns and reflection questions when the analyzer sends them', async () => {
    mocked.analysisResult.mockResolvedValue(
      resultFixture({
        overall: {
          ...resultFixture().overall!,
          patterns: ['You sent about twice as many messages as they did in this conversation (4 to 2).'],
          reflection_questions: ['Setting how they responded aside for a moment: did you actually enjoy this conversation?'],
        },
      }),
    );
    render(<AnalysisResultScreen {...props} />);
    await flush();

    fireEvent.press(screen.getByLabelText('More takeaways'));
    await flush();

    expect(screen.getByText('A pattern we noticed')).toBeTruthy();
    expect(screen.getByText(/twice as many messages/)).toBeTruthy();
    expect(screen.getByText('Worth asking yourself')).toBeTruthy();
    expect(screen.getByText(/did you actually enjoy this conversation/)).toBeTruthy();
  });

  it('shows the loading state for pending/running and polls every 2s until it settles', async () => {
    mocked.analysisResult
      .mockResolvedValueOnce(resultFixture({ status: 'pending', segments: null, overall: null }))
      .mockResolvedValueOnce(resultFixture({ status: 'running', segments: null, overall: null }))
      .mockResolvedValueOnce(resultFixture());
    render(<AnalysisResultScreen {...props} />);
    await flush();
    expect(screen.getByText('Queued for analysis…')).toBeTruthy();

    await act(async () => {
      jest.advanceTimersByTime(2000);
    });
    expect(screen.getByText('Scoring your conversation…')).toBeTruthy();

    await act(async () => {
      jest.advanceTimersByTime(2000);
    });
    expect(screen.getByText('Warm and curious.')).toBeTruthy();
    expect(mocked.analysisResult).toHaveBeenCalledTimes(3);
  });

  it('gives up after 5 poll failures with backoff, and "Try again" resets and re-polls', async () => {
    mocked.analysisResult.mockRejectedValue(new Error('gateway timeout'));
    render(<AnalysisResultScreen {...props} />);
    await flush();
    // failures 1..4 schedule retries at 2s, 4s, 6s, 8s
    for (let i = 1; i <= 4; i += 1) {
      expect(screen.queryByText('We lost the thread')).toBeNull();
      await act(async () => {
        jest.advanceTimersByTime(2000 * i);
      });
    }
    expect(mocked.analysisResult).toHaveBeenCalledTimes(5);
    expect(screen.getByText('We lost the thread')).toBeTruthy();
    expect(screen.getByText('We couldn’t load your analysis. Please try again.')).toBeTruthy();
    expect(screen.queryByText('gateway timeout')).toBeNull();

    mocked.analysisResult.mockResolvedValue(resultFixture());
    fireEvent.press(screen.getByText('Try again'));
    await flush();
    expect(screen.queryByText('We lost the thread')).toBeNull();
    expect(screen.getByText('Warm and curious.')).toBeTruthy();
  });

  it('a failed analysis offers "Try again", which re-queues and follows the new analysis id', async () => {
    mocked.analysisResult.mockResolvedValueOnce(resultFixture({ status: 'failed', error: 'model crashed' }));
    mocked.reanalyzeConversation.mockResolvedValue(resultFixture({ id: 'a2', status: 'pending', segments: null, overall: null }));
    mocked.analysisResult.mockResolvedValue(resultFixture({ id: 'a2' }));
    render(<AnalysisResultScreen {...props} />);
    await flush();
    expect(screen.getByText('Analysis failed')).toBeTruthy();
    expect(screen.getByText('We couldn’t score this conversation. Please try again.')).toBeTruthy();
    expect(screen.queryByText('model crashed')).toBeNull();

    fireEvent.press(screen.getByText('Try again'));
    await flush();
    expect(mocked.reanalyzeConversation).toHaveBeenCalledWith('conv1');
    await flush();
    expect(mocked.analysisResult).toHaveBeenLastCalledWith('a2');
    expect(screen.getByText('Warm and curious.')).toBeTruthy();
  });

  it('shows safe copy if re-queueing fails and lets the user retry again', async () => {
    mocked.analysisResult.mockResolvedValue(resultFixture({ status: 'failed', error: 'model crashed' }));
    mocked.reanalyzeConversation
      .mockRejectedValueOnce(new Error('queue full'))
      .mockResolvedValueOnce(resultFixture({ id: 'a2', status: 'pending', segments: null, overall: null }));
    render(<AnalysisResultScreen {...props} />);
    await flush();
    fireEvent.press(screen.getByText('Try again'));
    await flush();
    expect(screen.getByText('We couldn’t restart the analysis. Please try again.')).toBeTruthy();
    expect(screen.queryByText('queue full')).toBeNull();
    expect(screen.getByText('Analysis failed')).toBeTruthy();

    mocked.analysisResult.mockResolvedValue(resultFixture({ id: 'a2' }));
    fireEvent.press(screen.getByText('Try again'));
    await flush();
    expect(mocked.reanalyzeConversation).toHaveBeenCalledTimes(2);
    expect(mocked.analysisResult).toHaveBeenLastCalledWith('a2');
    expect(screen.getByText('Warm and curious.')).toBeTruthy();
  });

  it('labelling the outcome posts the consented label and shows the thanks/failure copy', async () => {
    mocked.analysisResult.mockResolvedValue(resultFixture());
    mocked.labelConversation.mockResolvedValueOnce(undefined as never).mockRejectedValueOnce(new Error('label failed'));
    render(<AnalysisResultScreen {...props} />);
    await flush();

    fireEvent.press(screen.getByText('Ghosted'));
    await flush();
    expect(mocked.labelConversation).toHaveBeenCalledWith('conv1', { outcome: 'ghosted', reply_received: false, consented: true });
    expect(screen.getByText('Thanks — this helps train the model.')).toBeTruthy();

    fireEvent.press(screen.getByText('Date set'));
    await flush();
    expect(mocked.labelConversation).toHaveBeenLastCalledWith('conv1', { outcome: 'date_set', reply_received: true, consented: true });
    expect(screen.getByText('label failed')).toBeTruthy();
  });

  it('keeps the transcript collapsed until asked, then loads and shows it', async () => {
    mocked.analysisResult.mockResolvedValue(resultFixture());
    mocked.conversationMessages.mockResolvedValue([
      { position: 0, sender: 'self', body: 'hey, how was your weekend?', sent_at: '2030-01-01T00:00:00Z' },
      { position: 1, sender: 'match', body: 'pretty good! yours?', sent_at: '2030-01-01T00:01:00Z' },
    ]);
    render(<AnalysisResultScreen {...props} />);
    await flush();

    expect(mocked.conversationMessages).not.toHaveBeenCalled();
    expect(screen.queryByText('hey, how was your weekend?')).toBeNull();

    fireEvent.press(screen.getByLabelText('Original transcript'));
    await flush();

    expect(mocked.conversationMessages).toHaveBeenCalledWith('conv1');
    expect(screen.getByText('hey, how was your weekend?')).toBeTruthy();
    expect(screen.getByText('pretty good! yours?')).toBeTruthy();
    expect(screen.getByText('2 messages')).toBeTruthy();
  });

  it('shows a safe error when the transcript fails to load and retries on re-expand', async () => {
    mocked.analysisResult.mockResolvedValue(resultFixture());
    mocked.conversationMessages
      .mockRejectedValueOnce(new Error('transcript offline'))
      .mockResolvedValueOnce([{ position: 0, sender: 'self', body: 'first message', sent_at: '2030-01-01T00:00:00Z' }]);
    render(<AnalysisResultScreen {...props} />);
    await flush();

    fireEvent.press(screen.getByLabelText('Original transcript'));
    await flush();
    expect(screen.getByText('transcript offline')).toBeTruthy();

    fireEvent.press(screen.getByLabelText('Original transcript'));
    fireEvent.press(screen.getByLabelText('Original transcript'));
    await flush();
    expect(screen.getByText('first message')).toBeTruthy();
    expect(mocked.conversationMessages).toHaveBeenCalledTimes(2);
  });
});
