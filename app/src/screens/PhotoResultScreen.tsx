import type { NativeStackScreenProps } from '@react-navigation/native-stack';
import React from 'react';
import { Text, View } from 'react-native';

import { api } from '../api/client';
import { ImageVerdicts } from '../components/ImageVerdicts';
import { EmptyState, IconDisc, PageHeader, SectionHeader, SkeletonCard } from '../components/kit';
import { Screen } from '../components/ui';
import { useAsync } from '../hooks/useAsync';
import type { AnalysisStackParams } from '../navigation/types';
import { shared, type } from '../theme';
import { formatWhen } from './MySessionsScreen';

/** Reopens a stored photo analysis: the uploaded images plus their verdicts. */
export default function PhotoResultScreen({
  route,
}: NativeStackScreenProps<AnalysisStackParams, 'PhotoResult'>): React.ReactElement {
  const { imageAnalysisID } = route.params;
  const { data, error, loading, reload } = useAsync(() => api.imageAnalysis(imageAnalysisID), [imageAnalysisID]);

  if (loading && !data) {
    return (
      <Screen>
        <SkeletonCard />
        <SkeletonCard />
      </Screen>
    );
  }
  if (error || !data) {
    return (
      <Screen>
        <EmptyState
          icon="cloud-offline-outline"
          hue="rose"
          title="Couldn’t load this photo analysis"
          text={error ?? 'It may no longer be available.'}
          action={{ label: 'Try again', icon: 'refresh-outline', onPress: () => void reload() }}
        />
      </Screen>
    );
  }

  // Stored refs are either inline base64 or an https url; both render as a uri.
  const thumbs = data.images.map((ref) =>
    ref.base64 ? `data:${ref.media_type ?? 'image/jpeg'};base64,${ref.base64}` : (ref.url ?? null),
  );

  return (
    <Screen>
      <PageHeader
        eyebrow="Photo feedback"
        title="Your photos, reviewed"
        subtitle={formatWhen(data.created_at)}
        gradient="sunrise"
        aside={<IconDisc icon="images-outline" hue="sun" size={52} />}
      />
      {data.preferences ? (
        <View style={shared.card}>
          <SectionHeader title="What you were looking for" icon="search-outline" hue="sky" />
          <Text style={type.body}>{data.preferences}</Text>
        </View>
      ) : null}
      <ImageVerdicts result={data.result} thumbs={thumbs} />
    </Screen>
  );
}
