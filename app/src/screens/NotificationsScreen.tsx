import { type NavigationProp } from '@react-navigation/native';
import type { NativeStackScreenProps } from '@react-navigation/native-stack';
import React from 'react';
import { FlatList, Text, View } from 'react-native';

import { api } from '../api/client';
import type { AppNotification } from '../api/types';
import {
  EmptyState,
  IconDisc,
  ListCard,
  MetaRow,
  PageHeader,
  SkeletonCard,
  type Hue,
} from '../components/kit';
import { Screen } from '../components/ui';
import { useAsync } from '../hooks/useAsync';
import type { ChatsStackParams, RootTabParams } from '../navigation/types';
import type { IconName } from '../components/ui';
import { shared } from '../theme';
import { formatWhen } from './MySessionsScreen';

interface Rendered {
  icon: IconName;
  hue: Hue;
  title: string;
  body: string;
  /** Where tapping the card goes, when the kind has a destination. */
  go?: () => void;
}

function payloadString(payload: Record<string, unknown>, key: string): string | null {
  const v = payload[key];
  return typeof v === 'string' && v !== '' ? v : null;
}

function describe(
  item: AppNotification,
  navigation: NativeStackScreenProps<ChatsStackParams, 'Notifications'>['navigation'],
): Rendered {
  switch (item.kind) {
    case 'analysis_ready': {
      const analysisID = payloadString(item.payload, 'analysis_id');
      const conversationID = payloadString(item.payload, 'conversation_id');
      return {
        icon: 'sparkles-outline',
        hue: 'sun',
        title: 'Your analysis is ready',
        body: 'Open it to see how the conversation landed.',
        go:
          analysisID && conversationID
            ? () =>
                navigation
                  .getParent<NavigationProp<RootTabParams>>()
                  ?.navigate('Analyse', { screen: 'Result', params: { analysisID, conversationID } })
            : undefined,
      };
    }
    case 'analysis_failed':
      return {
        icon: 'sparkles-outline',
        hue: 'sun',
        title: "Analysis didn't finish",
        body: 'Something went wrong scoring that conversation - you can try again from its history entry.',
      };
    case 'crew_invite':
      return {
        icon: 'people-outline',
        hue: 'sky',
        title: 'Crew invite',
        body: 'A small group of people at a similar point in their journey wants you in.',
      };
    case 'crew_checkin': {
      const prompt = payloadString(item.payload, 'prompt');
      return {
        icon: 'chatbubbles-outline',
        hue: 'sage',
        title: 'Crew check-in',
        body: prompt ? `This week's rep: ${prompt}` : 'Your crew has a weekly prompt ready.',
      };
    }
    default:
      return {
        icon: 'notifications-outline',
        hue: 'rose',
        title: item.kind.replace(/_/g, ' '),
        body: 'Something new from Dating Humane.',
      };
  }
}

export default function NotificationsScreen({
  navigation,
}: NativeStackScreenProps<ChatsStackParams, 'Notifications'>): React.ReactElement {
  const { data, error, loading } = useAsync(() => api.notifications(), []);
  const items = data ?? [];

  return (
    <Screen scroll={false}>
      <FlatList
        data={items}
        keyExtractor={(item) => item.id}
        contentContainerStyle={{ gap: 12, paddingBottom: 24 }}
        ListHeaderComponent={
          <View style={{ gap: 16, marginBottom: 4 }}>
            <PageHeader
              eyebrow="Activity"
              title="Notifications"
              subtitle="Analysis results, crew invites and weekly check-ins."
              gradient="sky"
            />
            {error ? <Text style={shared.error}>{error}</Text> : null}
            {loading && !data ? <SkeletonCard /> : null}
          </View>
        }
        ListEmptyComponent={
          loading || error ? null : (
            <EmptyState
              icon="notifications-outline"
              hue="sky"
              title="Nothing yet"
              text="Analysis results, crew invites and weekly check-ins land here."
            />
          )
        }
        renderItem={({ item }) => {
          const view = describe(item, navigation);
          return (
            <ListCard
              onPress={view.go}
              leading={<IconDisc icon={view.icon} hue={view.hue} size={40} />}
              title={view.title}
              subtitle={view.body}
            >
              <MetaRow icon="time-outline" text={formatWhen(item.created_at)} />
            </ListCard>
          );
        }}
      />
    </Screen>
  );
}
