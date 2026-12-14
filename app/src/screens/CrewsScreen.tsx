import type { NativeStackScreenProps } from '@react-navigation/native-stack';
import React, { useState } from 'react';
import { Text, View } from 'react-native';

import { api } from '../api/client';
import type { Crew, CrewInvite } from '../api/types';
import {
  Avatar,
  EmptyState,
  ListCard,
  MetaRow,
  PageHeader,
  SectionHeader,
  SkeletonCard,
  StatusPill,
} from '../components/kit';
import { Button, Field, Screen } from '../components/ui';
import { COACHING_GOAL_LABELS } from '../lib/coachingGoals';
import { useAsync } from '../hooks/useAsync';
import type { ChatsStackParams } from '../navigation/types';
import { colors, shared, type } from '../theme';

const LIVE_STATUSES = new Set(['forming', 'active', 'paused']);

function goalLabels(goals: string[]): string {
  return goals.map((g) => COACHING_GOAL_LABELS[g as keyof typeof COACHING_GOAL_LABELS]?.title ?? g).join(' · ');
}

function InviteCard({
  invite,
  onAnswer,
}: {
  invite: CrewInvite;
  onAnswer: (accept: boolean) => Promise<void>;
}): React.ReactElement {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const answer = async (accept: boolean) => {
    setBusy(true);
    setError(null);
    try {
      await onAnswer(accept);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not answer the invite.');
      setBusy(false);
    }
  };
  return (
    <ListCard
      leading={<Avatar name="?" size={52} />}
      title="Crew invite"
      subtitle={`Sent ${new Date(invite.invited_at).toLocaleDateString()}`}
    >
      <Text style={[type.caption, shared.muted]}>
        A small group of people working on similar goals. Accepting opens a private group chat - your
        conversations and scores stay private.
      </Text>
      {error ? <Text style={shared.error}>{error}</Text> : null}
      <View style={shared.row}>
        <View style={{ flex: 1 }}>
          <Button label="Join" icon="checkmark" loading={busy} onPress={() => void answer(true)} />
        </View>
        <View style={{ flex: 1 }}>
          <Button
            label="Decline"
            variant="secondary"
            disabled={busy}
            onPress={() => void answer(false)}
          />
        </View>
      </View>
    </ListCard>
  );
}

function CrewCard({
  crew,
  threadID,
  onChanged,
  onOpenChat,
}: {
  crew: Crew;
  threadID?: string;
  onChanged: () => Promise<void>;
  onOpenChat: (threadID: string) => void;
}): React.ReactElement {
  const [reporting, setReporting] = useState(false);
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reported, setReported] = useState(false);

  const act = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      await onChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Something went wrong.');
      setBusy(false);
    }
  };

  const submitReport = () =>
    act(async () => {
      await api.reportCrew(crew.id, reason.trim());
      setReporting(false);
      setReason('');
      setReported(true);
    });

  const paused = crew.status === 'paused';
  return (
    <ListCard
      leading={<Avatar name="crew" size={52} />}
      title={crew.status === 'forming' ? 'Crew forming' : paused ? 'Crew paused' : 'Your crew'}
      subtitle={
        paused
          ? 'Paused while a report is reviewed.'
          : crew.status === 'forming'
            ? 'Waiting for everyone to accept.'
            : `${crew.members.length} members`
      }
      trailing={
        <StatusPill
          text={crew.status}
          tone={paused ? colors.flat : crew.status === 'active' ? colors.engaging : colors.muted}
        />
      }
    >
      {crew.members.map((m) => (
        <View key={m.user_id} style={shared.row}>
          <Avatar name={m.display_name} size={32} />
          <View style={{ flex: 1 }}>
            <Text style={type.body}>{m.display_name}</Text>
            <Text style={[type.caption, shared.muted]}>{goalLabels(m.coaching_goals)}</Text>
          </View>
          {m.status === 'invited' ? <StatusPill text="invited" tone={colors.muted} /> : null}
        </View>
      ))}
      {error ? <Text style={shared.error}>{error}</Text> : null}
      {reported ? (
        <Text style={[type.caption, { color: colors.engaging }]}>
          Report sent - the crew is paused while it is reviewed.
        </Text>
      ) : null}
      {reporting ? (
        <View style={{ gap: 8 }}>
          <Field
            label="What happened? (the crew is paused while this is reviewed)"
            value={reason}
            onChangeText={setReason}
            multiline
            maxLength={1000}
          />
          <View style={shared.row}>
            <View style={{ flex: 1 }}>
              <Button
                label="Send report"
                loading={busy}
                disabled={!reason.trim()}
                onPress={() => void submitReport()}
              />
            </View>
            <View style={{ flex: 1 }}>
              <Button label="Cancel" variant="secondary" disabled={busy} onPress={() => setReporting(false)} />
            </View>
          </View>
        </View>
      ) : (
        <View style={shared.row}>
          {threadID && !paused ? (
            <View style={{ flex: 1 }}>
              <Button label="Open crew chat" icon="chatbubbles-outline" onPress={() => onOpenChat(threadID)} />
            </View>
          ) : null}
          <View style={{ flex: 1 }}>
            <Button
              label="Report a concern"
              variant="secondary"
              icon="flag-outline"
              disabled={busy || paused}
              onPress={() => setReporting(true)}
            />
          </View>
          <View style={{ flex: 1 }}>
            <Button
              label="Leave crew"
              variant="secondary"
              icon="exit-outline"
              loading={busy}
              onPress={() => void act(() => api.leaveCrew())}
            />
          </View>
        </View>
      )}
    </ListCard>
  );
}

export default function CrewsScreen({
  navigation,
}: NativeStackScreenProps<ChatsStackParams, 'Crew'>): React.ReactElement {
  const { data, error, loading, reload } = useAsync(() => api.crewMe(), []);
  const threads = useAsync(() => api.threads(), []);
  const [actionError, setActionError] = useState<string | null>(null);

  const crews = (data?.crews ?? []).filter((c) => LIVE_STATUSES.has(c.status));
  const invites = data?.pending_invites ?? [];
  const threadFor = (crewID: string) =>
    (threads.data ?? []).find((t) => t.kind === 'crew' && t.crew_id === crewID)?.id;

  const answer = async (crewID: string, accept: boolean) => {
    setActionError(null);
    try {
      await api.respondCrewInvite(crewID, accept);
      await reload();
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Could not answer the invite.');
      throw err;
    }
  };

  return (
    <Screen>
      <PageHeader
        eyebrow="Community"
        title="Your crew"
        subtitle="A small group of people at a similar point in their journey. Private chat, shared reps, no scores."
        gradient="sky"
      />
      {error ? <Text style={shared.error}>{error}</Text> : null}
      {actionError ? <Text style={shared.error}>{actionError}</Text> : null}
      {loading && !data ? <SkeletonCard /> : null}
      {!loading && !error && crews.length === 0 && invites.length === 0 ? (
        <EmptyState
          icon="people-outline"
          hue="sky"
          title="No crew yet"
          text="Opt in under Account → Peer crew and the nightly matcher will introduce you to a few people working on the same goals."
        />
      ) : null}
      {invites.length > 0 ? (
        <View style={{ gap: 12 }}>
          <SectionHeader title="Invites" caption="Someone's crew is looking for you." icon="mail-outline" hue="sun" />
          {invites.map((inv) => (
            <InviteCard key={inv.id} invite={inv} onAnswer={(accept) => answer(inv.id, accept)} />
          ))}
        </View>
      ) : null}
      {crews.map((crew) => (
        <CrewCard
          key={crew.id}
          crew={crew}
          threadID={crew.member_status === 'active' ? threadFor(crew.id) : undefined}
          onChanged={reload}
          onOpenChat={(threadID) => navigation.navigate('Chat', { threadID, title: 'Your crew' })}
        />
      ))}
    </Screen>
  );
}
