import { Ionicons } from '@expo/vector-icons';
import * as ImagePicker from 'expo-image-picker';
import type { NativeStackScreenProps } from '@react-navigation/native-stack';
import React, { useState } from 'react';
import { Image, Pressable, StyleSheet, Text, View } from 'react-native';

import { api } from '../api/client';
import type { AnalysisImageInput, ImageAnalysisResult } from '../api/types';
import { ImageVerdicts } from '../components/ImageVerdicts';
import { MAX_ANALYSIS_IMAGES, mediaTypeFor, type MediaType } from '../images';
import { IconDisc, PageHeader, SectionHeader, StatRow, StatTile } from '../components/kit';
import { Button, Field, Screen } from '../components/ui';
import type { AnalysisStackParams } from '../navigation/types';
import { colors, radii, shared, type } from '../theme';

interface PickedPhoto {
  uri: string;
  base64: string;
  mediaType: MediaType;
}

export default function PhotoFeedbackScreen({
  navigation,
}: NativeStackScreenProps<AnalysisStackParams, 'Photos'>): React.ReactElement {
  const [photos, setPhotos] = useState<PickedPhoto[]>([]);
  const [preferences, setPreferences] = useState('');
  const [result, setResult] = useState<ImageAnalysisResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const pick = async () => {
    const picked = await ImagePicker.launchImageLibraryAsync({
      mediaTypes: ['images'],
      allowsMultipleSelection: true,
      base64: true,
      quality: 0.85,
    });
    if (picked.canceled) return;
    const room = MAX_ANALYSIS_IMAGES - photos.length;
    const usable = picked.assets.filter((a) => typeof a.base64 === 'string' && a.base64.length > 0);
    const skipped = picked.assets.length - usable.length;
    const next = usable.slice(0, Math.max(room, 0)).map((a) => ({
      uri: a.uri,
      base64: a.base64 as string,
      mediaType: mediaTypeFor(a),
    }));
    setPhotos((prev) => [...prev, ...next].slice(0, MAX_ANALYSIS_IMAGES));
    setResult(null);
    if (skipped > 0 || usable.length > next.length) {
      setNotice('Some images could not be read or the 10-photo limit was reached; only readable photos up to the limit were added.');
    } else {
      setNotice(null);
    }
  };

  const submit = async () => {
    if (photos.length === 0) {
      setError('Choose at least one photo first.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const images: AnalysisImageInput[] = photos.map((p) => ({ base64: p.base64, media_type: p.mediaType }));
      const detail = await api.analyzeImages({ images, preferences: preferences.trim() || undefined });
      setResult(detail.result);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'could not analyze photos');
    } finally {
      setBusy(false);
    }
  };

  return (
    <Screen>
      <PageHeader
        eyebrow="Photo feedback"
        title="Analyse your photos"
        subtitle="Pick profile photos and get a verdict on clarity and whether you are the clear subject."
        gradient="sunrise"
        aside={<IconDisc icon="images-outline" hue="sun" size={52} />}
      />
      <View style={shared.card}>
        <SectionHeader title="Your photos" caption="Up to 10, originals work best." icon="image-outline" hue="sky" />
        {photos.length > 0 ? (
          <View style={styles.thumbs}>
            {photos.map((p, i) => (
              <View key={`${p.uri}-${i}`} style={styles.thumb}>
                <Image source={{ uri: p.uri }} style={styles.thumbImage} resizeMode="cover" />
                <Pressable
                  style={styles.thumbBadge}
                  accessibilityRole="button"
                  accessibilityLabel={`Remove photo ${i + 1}`}
                  onPress={() => setPhotos((prev) => prev.filter((_, j) => j !== i))}
                  hitSlop={8}
                >
                  <Ionicons name="close" size={12} color={colors.primaryText} />
                </Pressable>
              </View>
            ))}
          </View>
        ) : null}
        <StatRow>
          <StatTile value={photos.length} label="Selected" />
        </StatRow>
        <Field
          label="What are you looking for? (optional)"
          value={preferences}
          onChangeText={setPreferences}
          placeholder="Someone who loves slow mornings and good food"
        />
        {notice ? <Text style={[type.caption, { color: colors.neutral }]}>{notice}</Text> : null}
        {error ? <Text style={shared.error}>{error}</Text> : null}
        <Button label="Choose photos" icon="images-outline" variant="secondary" onPress={pick} disabled={busy || photos.length >= MAX_ANALYSIS_IMAGES} />
        <Button label="Get feedback" icon="sparkles-outline" onPress={submit} loading={busy} />
      </View>
      {result ? <ImageVerdicts result={result} /> : null}
    </Screen>
  );
}

const styles = StyleSheet.create({
  thumbs: { flexDirection: 'row', flexWrap: 'wrap', gap: 10 },
  thumb: {
    width: 72,
    height: 72,
    borderRadius: radii.md,
    overflow: 'hidden',
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surfaceSunken,
  },
  thumbImage: { width: '100%', height: '100%' },
  thumbBadge: {
    position: 'absolute',
    top: 4,
    right: 4,
    width: 20,
    height: 20,
    borderRadius: 10,
    backgroundColor: colors.primary,
    alignItems: 'center',
    justifyContent: 'center',
  },
});
