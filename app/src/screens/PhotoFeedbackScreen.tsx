import { Ionicons } from '@expo/vector-icons';
import * as ImagePicker from 'expo-image-picker';
import type { NativeStackScreenProps } from '@react-navigation/native-stack';
import React, { useState } from 'react';
import { Image, Pressable, StyleSheet, Text, View } from 'react-native';

import { api } from '../api/client';
import type { AnalysisImageInput, ImageAnalysisResult } from '../api/types';
import { IconDisc, PageHeader, SectionHeader, StatRow, StatTile } from '../components/kit';
import { Badge, Button, Field, ScoreBar, Screen } from '../components/ui';
import type { AnalysisStackParams } from '../navigation/types';
import { colors, fonts, radii, shared, type } from '../theme';

/** Server-side cap on one /analysis/images request. */
const MAX_PHOTOS = 10;

const MEDIA_TYPES = ['image/jpeg', 'image/png', 'image/webp', 'image/gif'] as const;
type MediaType = (typeof MEDIA_TYPES)[number];

interface PickedPhoto {
  uri: string;
  base64: string;
  mediaType: MediaType;
}

function extensionOf(name: string): string {
  const dot = name.lastIndexOf('.');
  return dot === -1 ? '' : name.slice(dot + 1).toLowerCase();
}

/** Resolve the wire media_type: the picker's mimeType when whitelisted, else the file extension, else jpeg. */
function mediaTypeFor(asset: ImagePicker.ImagePickerAsset): MediaType {
  const mime = asset.mimeType ?? '';
  if ((MEDIA_TYPES as readonly string[]).includes(mime)) return mime as MediaType;
  const ext = extensionOf(asset.fileName ?? asset.uri);
  const byExt: Record<string, MediaType> = {
    jpg: 'image/jpeg',
    jpeg: 'image/jpeg',
    png: 'image/png',
    webp: 'image/webp',
    gif: 'image/gif',
  };
  return byExt[ext] ?? 'image/jpeg';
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
    const room = MAX_PHOTOS - photos.length;
    const usable = picked.assets.filter((a) => typeof a.base64 === 'string' && a.base64.length > 0);
    const skipped = picked.assets.length - usable.length;
    const next = usable.slice(0, Math.max(room, 0)).map((a) => ({
      uri: a.uri,
      base64: a.base64 as string,
      mediaType: mediaTypeFor(a),
    }));
    setPhotos((prev) => [...prev, ...next].slice(0, MAX_PHOTOS));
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
      setResult(await api.analyzeImages({ images, preferences: preferences.trim() || undefined }));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'could not analyze photos');
    } finally {
      setBusy(false);
    }
  };

  const clearScore = (score: number) => `${Math.round(Math.max(0, Math.min(1, score)) * 100)}%`;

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
        <Button label="Choose photos" icon="images-outline" variant="secondary" onPress={pick} disabled={busy || photos.length >= MAX_PHOTOS} />
        <Button label="Get feedback" icon="sparkles-outline" onPress={submit} loading={busy} />
      </View>
      {result ? (
        <View style={{ gap: 12 }}>
          <View style={shared.card}>
            <SectionHeader title="The set" caption={`model ${result.model_version}`} icon="albums-outline" hue="rose" />
            <Text style={type.body}>{result.overall.summary}</Text>
            {result.overall.strengths.length > 0 ? (
              <View style={{ gap: 4 }}>
                {result.overall.strengths.map((s) => (
                  <Text key={s} style={type.caption}>· {s}</Text>
                ))}
              </View>
            ) : null}
            {result.overall.improvements.length > 0 ? (
              <View style={{ gap: 4 }}>
                {result.overall.improvements.map((s) => (
                  <Text key={s} style={type.caption}>· {s}</Text>
                ))}
              </View>
            ) : null}
          </View>
          {result.images.map((img) => (
            <View key={img.index} style={shared.card}>
              <View style={styles.resultHeader}>
                <Text style={type.subheading}>Photo {img.index + 1}</Text>
                <View style={styles.badges}>
                  {img.is_clear ? <Badge text="Clear" tone={colors.engaging} /> : <Badge text="Soft" tone={colors.neutral} />}
                  {img.is_customer_focal_point ? (
                    <Badge text="You're the subject" tone={colors.sageDeep} />
                  ) : (
                    <Badge text="Check the focus" tone={colors.neutral} />
                  )}
                </View>
              </View>
              <View style={{ gap: 8 }}>
                <View style={styles.scoreRow}>
                  <Text style={type.caption}>Clarity</Text>
                  <ScoreBar score={img.clarity_score} />
                  <Text style={styles.scoreValue}>{clearScore(img.clarity_score)}</Text>
                </View>
                <View style={styles.scoreRow}>
                  <Text style={type.caption}>Focal point</Text>
                  <ScoreBar score={img.subject_focus_score} />
                  <Text style={styles.scoreValue}>{clearScore(img.subject_focus_score)}</Text>
                </View>
              </View>
              <Text style={type.body}>{img.feedback}</Text>
            </View>
          ))}
        </View>
      ) : null}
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
  resultHeader: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' },
  badges: { flexDirection: 'row', gap: 6, flexWrap: 'wrap' },
  scoreRow: { flexDirection: 'row', alignItems: 'center', gap: 10 },
  scoreValue: { fontFamily: fonts.sansBold, fontSize: 13, color: colors.text, minWidth: 34, textAlign: 'right' },
});
