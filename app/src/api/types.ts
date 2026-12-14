// Mirrors the JSON emitted by the Go backend.

export type Role = 'user' | 'coach' | 'admin';

export interface Profile {
  id: string;
  email: string;
  display_name: string;
  role: Role;
  email_verified: boolean;
  dating_styles: DatingStyle[];
  phases_strong: DatingPhase[];
  phases_working_on: DatingPhase[];
  /** Free text: what the user is looking for. The analyzer tailors its hints to it. */
  dating_preferences: string;
  /** Coaching-brain pillars the user wants to improve on; each message analysis scores them. */
  coaching_goals: CoachingGoal[];
  /** Opt-in to nightly peer-crew matching; absent on sessions persisted before the field existed. */
  crew_opt_in?: boolean;
}

// Vocabularies mirror auth.DatingStyles / auth.DatingPhases in the backend.
export const DATING_STYLES = [
  'in_person',
  'tinder',
  'hinge',
  'bumble',
  'coffee_meets_bagel',
  'match',
  'okcupid',
  'feeld',
  'speed_dating',
  'friends_intro',
] as const;
export type DatingStyle = (typeof DATING_STYLES)[number];

export const DATING_PHASES = [
  'opening',
  'first_messages',
  'building_rapport',
  'flirting',
  'asking_out',
  'first_date',
  'follow_up',
  'defining_relationship',
] as const;
export type DatingPhase = (typeof DATING_PHASES)[number];

// Mirrors auth.CoachingGoals in the backend and PILLAR_KEYS in the ML analyzer.
export const COACHING_GOALS = ['agency', 'feedback', 'support'] as const;
export type CoachingGoal = (typeof COACHING_GOALS)[number];

export interface DatingProfileInput {
  dating_styles: DatingStyle[];
  phases_strong: DatingPhase[];
  phases_working_on: DatingPhase[];
  /** Trimmed server-side and capped at MAX_DATING_PREFERENCES_LEN characters. */
  dating_preferences: string;
  coaching_goals: CoachingGoal[];
  /** Tri-state like the backend: omitted preserves the stored value. */
  crew_opt_in?: boolean;
}

// Mirrors auth.MaxDatingPreferencesLen in the backend.
export const MAX_DATING_PREFERENCES_LEN = 2000;

// --- crews -----------------------------------------------------------------

/** One seat in a peer accountability crew; members never see each other's analyses. */
export interface CrewMember {
  user_id: string;
  display_name: string;
  coaching_goals: CoachingGoal[];
  status: 'invited' | 'active';
  joined_at?: string | null;
}

export type CrewStatus = 'forming' | 'active' | 'paused' | 'dissolved';

export interface Crew {
  id: string;
  status: CrewStatus;
  /** The caller's own seat status within this crew. */
  member_status: 'invited' | 'active';
  members: CrewMember[];
}

export interface CrewInvite {
  id: string;
  invited_at: string;
}

export interface CrewMe {
  crews: Crew[];
  pending_invites: CrewInvite[];
}

export interface CrewReport {
  id: string;
  crew_id: string;
  reporter_id: string;
  message_id?: string | null;
  reason: string;
  status: 'open' | 'reviewed' | 'actioned' | 'dismissed';
  created_at: string;
  crew_status: CrewStatus;
}

export interface AuthSession {
  token: string;
  /** Absent on responses that do not open a full session, e.g. sign-up. */
  refresh_token?: string;
  expires_at: string;
  user: Profile;
}

/** Admin review state of a coach profile; only 'approved' coaches are listed and bookable. */
export type CoachApprovalStatus = 'pending' | 'approved' | 'rejected';

export interface Coach {
  id: string;
  display_name: string;
  headline: string;
  bio: string;
  specialties: string[];
  phases: DatingPhase[];
  hourly_rate_cents: number;
  timezone: string;
  years_experience: number;
  accepting_clients: boolean;
  /** Mean client rating 1-5; 0 when review_count is 0. Used for ranking, never shown. */
  avg_rating: number;
  review_count: number;
  /** Reviews whose rating counts as recommending the coach; what the app displays. */
  recommend_count: number;
  approval_status: CoachApprovalStatus;
}

/** A client's rating of a coach; only clients with a completed session may leave one. */
export interface CoachReview {
  id: string;
  coach_id: string;
  user_id: string;
  reviewer_name: string;
  session_id?: string;
  /** Private 1-5 score used for ranking; render `recommended` instead. */
  rating: number;
  recommended: boolean;
  comment: string;
  created_at: string;
  updated_at: string;
}

/** What the coach page shows in place of a star rating: recommendation counts, an overview and named strengths. */
export interface ReviewSummary {
  model_version: string;
  recommended: number;
  total: number;
  summary: string;
  strengths: string[];
}

export interface AvailabilityWindow {
  weekday: number;
  start_minute: number;
  end_minute: number;
}

export interface Slot {
  start: string;
  duration_minutes: number;
}

export type SessionStatus =
  | 'pending_payment'
  | 'pending'
  | 'scheduled'
  | 'declined'
  | 'expired'
  | 'completed'
  | 'cancelled'
  | 'no_show';

export type PaymentStatus =
  | 'not_required'
  | 'pending'
  | 'expiring'
  | 'authorized'
  | 'paid'
  | 'releasing'
  | 'released'
  | 'refund_due'
  | 'refunded'
  | 'failed';

/** Server-side feature switches the app must follow rather than decide itself. */
export interface CoachingConfig {
  payments_enabled: boolean;
}

export interface CoachingSession {
  id: string;
  user_id: string;
  coach_id: string;
  counterpart_name?: string;
  scheduled_time: string;
  duration_minutes: number;
  status: SessionStatus;
  topic: string;
  coach_notes?: string;
  /** Join link set by the coach; absent until they add one. */
  meeting_url?: string;
  payment_status: PaymentStatus;
  amount_cents: number;
  currency: string;
  hold_expires_at?: string;
  /** Only present on a booking response that must be paid for. */
  checkout_url?: string;
}

export interface ChatThread {
  id: string;
  kind: 'dm' | 'crew';
  /** DM threads only; absent on crew threads. */
  user_id?: string;
  /** DM threads only; absent on crew threads. */
  coach_id?: string;
  /** Crew threads only. */
  crew_id?: string;
  session_id?: string;
  counterpart_name?: string;
  status: 'active' | 'closed';
  last_message_at: string;
  counterpart_online: boolean;
}

export interface ChatMessage {
  id: string;
  thread_id: string;
  sender_id: string;
  body: string;
  created_at: string;
}

export type ChatEventType = 'message' | 'typing' | 'presence' | 'history' | 'error';

export interface ChatEvent {
  type: ChatEventType;
  thread_id?: string;
  message_id?: string;
  /** Sender-chosen id of a `message` send; echoed on its `message` echo and any `error` rejecting it. */
  client_id?: string;
  sender_id?: string;
  body?: string;
  typing?: boolean;
  online?: boolean;
  messages?: ChatMessage[];
  created_at?: string;
}

export interface Conversation {
  id: string;
  title: string;
  platform: string;
  match_name: string;
  created_at: string;
}

/** One stored line of a submitted transcript, in order (GET …/messages). */
export interface TranscriptMessage {
  position: number;
  sender: 'self' | 'match';
  body: string;
  sent_at: string;
}

export type SegmentLabel = 'engaging' | 'neutral' | 'flat';

export interface AnalysisSegment {
  start_position: number;
  end_position: number;
  engagement_score: number;
  label: SegmentLabel;
  comment: string;
}

export interface AnalysisOverall {
  engagement_score: number;
  summary: string;
  strengths: string[];
  improvements: string[];
  /** Open, inward questions for the user ("did I enjoy this?"). Absent/null on results stored before the analyzer emitted them. */
  reflection_questions?: string[] | null;
  /** Recurring behaviour named as an observation to think about, never a drafted reply. Absent/null on older results. */
  patterns?: string[] | null;
  /** One score per coaching goal the user picked, for goals the conversation gave evidence on. Absent/null on older results. */
  goal_scores?: GoalScore[] | null;
}

export interface GoalScore {
  goal: CoachingGoal;
  score: number;
  comment: string;
}

export type AnalysisStatus = 'pending' | 'running' | 'succeeded' | 'failed';

export interface AnalysisResult {
  id: string;
  conversation_id: string;
  status: AnalysisStatus;
  model_version: string;
  segments: AnalysisSegment[] | null;
  overall: AnalysisOverall | null;
  error?: string;
  created_at: string;
  completed_at?: string;
}

export interface ProfileScoreSource {
  analysis_id: string;
  conversation_id: string;
  submitted_at: string;
}

export interface ProfileScore {
  band: 'collecting_evidence' | 'strong' | 'developing' | 'needs_more_coaching';
  rubric_version: 'profile-v1';
  conversations_counted: number;
  minimum_conversations: number;
  evidence: ProfileScoreSource[];
}

/** One image for POST /analysis/images: an https URL or inline base64, exactly one set. */
export interface AnalysisImageInput {
  url?: string;
  base64?: string;
  media_type?: 'image/jpeg' | 'image/png' | 'image/webp' | 'image/gif';
}

export interface ImageAssessment {
  index: number;
  /** 0-1: sharp, well lit, well exposed. */
  clarity_score: number;
  is_clear: boolean;
  /** 0-1: the customer is unmistakably the main subject. */
  subject_focus_score: number;
  is_customer_focal_point: boolean;
  feedback: string;
}

/** Response of POST /analysis/images: per-photo verdicts plus a set-level summary. */
export interface ImageAnalysisResult {
  model_version: string;
  images: ImageAssessment[];
  overall: {
    summary: string;
    strengths: string[];
    improvements: string[];
  };
}

export interface SubmitMessage {
  sender: 'self' | 'match';
  body: string;
  sent_at?: string;
}

/** Response of POST /analysis/images and GET /analysis/images/{id}: the stored run. */
export interface ImageAnalysisDetail {
  id: string;
  created_at: string;
  preferences: string;
  model_version: string;
  /** The uploaded image refs, so the originals can be shown again. */
  images: AnalysisImageInput[];
  result: ImageAnalysisResult;
}

/** List row of GET /analysis/images: enough to recognise a run, no payloads. */
export interface ImageAnalysisSummary {
  id: string;
  created_at: string;
  preferences: string;
  image_count: number;
  summary: string;
  model_version: string;
}

/** Response of POST /analysis/transcribe: chat bubbles read off screenshots. */
export interface ChatTranscribeResult {
  model_version: string;
  messages: SubmitMessage[];
  note?: string | null;
  warning?: string | null;
}

export type ProbeKind = 'pattern-probe' | 'want-check' | 'before-you-send' | 'feeling-surface';

/** One open coaching question from POST /analysis/probe; never a suggested reply. */
export interface CoachingProbe {
  kind: ProbeKind;
  text: string;
  anchor_positions?: number[];
}

/** Response of POST /analysis/probe: probes to sit with before a draft is sent. */
export interface ProbeResult {
  model_version: string;
  probes: CoachingProbe[];
}

export type Outcome = 'ghosted' | 'kept_talking' | 'number_exchanged' | 'date_set';
