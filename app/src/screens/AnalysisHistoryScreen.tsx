import type { NativeStackScreenProps } from '@react-navigation/native-stack';
import React, { useRef, useState } from 'react';
import { SectionList, Text, View } from 'react-native';

import { api } from '../api/client';
import type { Conversation, ImageAnalysisSummary } from '../api/types';
import { EmptyState, IconDisc, ListCard, MetaRow, PageHeader, SectionHeader, SkeletonCard, type Hue } from '../components/kit';
import { Screen } from '../components/ui';
import { useAsync } from '../hooks/useAsync';
import type { AnalysisStackParams } from '../navigation/types';
import { shared } from '../theme';
import type { IconName } from '../components/ui';
import { formatWhen } from './MySessionsScreen';

type HistoryItem = Conversation | ImageAnalysisSummary;

interface HistorySection {
  key: 'conversations' | 'photos';
  title: string;
  icon: IconName;
  hue: Hue;
  data: HistoryItem[];
}

const isPhoto = (item: HistoryItem): item is ImageAnalysisSummary => 'image_count' in item;

export default function AnalysisHistoryScreen({
  navigation,
}: NativeStackScreenProps<AnalysisStackParams, 'History'>): React.ReactElement {
  const conversations = useAsync(() => api.conversations());
  const photos = useAsync(() => api.imageAnalyses());

  const [openError, setOpenError] = useState<{ conversationID: string; message: string } | null>(null);
  // Cards stay pressable while an open is in flight; only the latest tap may
  // navigate or report a failure.
  const openRequest = useRef(0);

  const open = async (conversationID: string) => {
    const request = ++openRequest.current;
    setOpenError(null);
    try {
      const result = await api.latestResult(conversationID);
      if (request !== openRequest.current) return;
      navigation.navigate('Result', { analysisID: result.id, conversationID });
    } catch (err) {
      if (request !== openRequest.current) return;
      setOpenError({
        conversationID,
        message: err instanceof Error ? err.message : 'could not open this analysis',
      });
    }
  };

  const allSections: HistorySection[] = [
    {
      key: 'conversations',
      title: 'Conversations',
      icon: 'chatbox-ellipses-outline',
      hue: 'sky',
      data: conversations.data ?? [],
    },
    {
      key: 'photos',
      title: 'Photo feedback',
      icon: 'images-outline',
      hue: 'sun',
      data: photos.data ?? [],
    },
  ];
  const sections = allSections.filter((section) => section.data.length > 0);

  const loading = (conversations.loading && !conversations.data) || (photos.loading && !photos.data);
  const failed = Boolean(conversations.error) || Boolean(photos.error);
  const empty = !loading && !failed && sections.length === 0;

  return (
    <Screen scroll={false}>
      <SectionList
        sections={sections}
        keyExtractor={(item) => item.id}
        contentContainerStyle={{ gap: 12, paddingBottom: 24 }}
        stickySectionHeadersEnabled={false}
        ListHeaderComponent={
          <View style={{ gap: 16, marginBottom: 4 }}>
            <PageHeader
              eyebrow="Your history"
              title="Past analyses"
              subtitle="Every conversation and photo set you have had looked at. Reopen one to see the feedback again."
              gradient="sky"
            />
            {conversations.error ? <Text style={shared.error}>{conversations.error}</Text> : null}
            {photos.error ? <Text style={shared.error}>{photos.error}</Text> : null}
            {loading ? (
              <>
                <SkeletonCard />
                <SkeletonCard />
              </>
            ) : null}
          </View>
        }
        ListEmptyComponent={
          empty ? (
            <EmptyState
              icon="document-text-outline"
              hue="sky"
              title="Nothing analysed yet"
              text="Paste a conversation or pick some photos on the Analyse tab and they will show up here."
              action={{ label: 'Analyse a conversation', icon: 'sparkles-outline', onPress: () => navigation.navigate('Submit') }}
            />
          ) : null
        }
        renderSectionHeader={({ section }) => (
          <View style={{ marginTop: 8 }}>
            <SectionHeader title={section.title} icon={section.icon} hue={section.hue} />
          </View>
        )}
        renderItem={({ item, section }) => {
          if (section.key === 'photos' && isPhoto(item)) {
            return (
              <ListCard
                onPress={() => navigation.navigate('PhotoResult', { imageAnalysisID: item.id })}
                leading={<IconDisc icon="images-outline" hue="sun" size={48} />}
                title={item.summary || `${item.image_count} photo${item.image_count === 1 ? '' : 's'}`}
                subtitle={item.preferences || 'Saved photo set'}
              >
                <View style={{ flexDirection: 'row', flexWrap: 'wrap', gap: 14 }}>
                  <MetaRow icon="images-outline" text={`${item.image_count} photo${item.image_count === 1 ? '' : 's'}`} />
                  <MetaRow icon="time-outline" text={formatWhen(item.created_at)} />
                </View>
              </ListCard>
            );
          }
          const conversation = item as Conversation;
          return (
            <ListCard
              onPress={() => void open(conversation.id)}
              leading={<IconDisc icon="chatbox-ellipses-outline" hue="sky" size={48} />}
              title={conversation.title || 'Untitled conversation'}
              subtitle={conversation.match_name ? `With ${conversation.match_name}` : 'No name given'}
            >
              <View style={{ flexDirection: 'row', flexWrap: 'wrap', gap: 14 }}>
                <MetaRow icon="phone-portrait-outline" text={conversation.platform} />
                <MetaRow icon="time-outline" text={formatWhen(conversation.created_at)} />
              </View>
              {openError?.conversationID === conversation.id ? <Text style={shared.error}>{openError.message}</Text> : null}
            </ListCard>
          );
        }}
      />
    </Screen>
  );
}
