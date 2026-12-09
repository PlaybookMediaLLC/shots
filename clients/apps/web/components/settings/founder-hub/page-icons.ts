'use client'

import {
  AddressBook,
  ArrowsClockwise,
  Bell,
  BookOpen,
  Brain,
  ChartLine,
  CheckSquare,
  Code,
  CreditCard,
  DownloadSimple,
  FileText,
  Gear,
  Gift,
  Lightning,
  LockKey,
  Microphone,
  ShieldCheck,
  Sun,
  User,
  UsersThree,
  VideoCamera,
  Waveform,
} from '@phosphor-icons/react'
import type { NavIcon } from '@/components/platform-shell/NavRow'
import type { FounderHubPage } from './pages'

/** Canonical Phosphor icon map for every Founder Hub section (shared by `/hub` nav and settings). */
export const FOUNDER_HUB_PAGE_ICONS = {
  account: User,
  general: Gear,
  appearance: Sun,
  dictionary: BookOpen,
  meetings: VideoCamera,
  privacy: ShieldCheck,
  notifications: Bell,
  permissions: LockKey,
  templates: FileText,
  dictation: Microphone,
  intelligence: Brain,
  transcription: Waveform,
  automations: Lightning,
  sync: ArrowsClockwise,
  todo: CheckSquare,
  developers: Code,
  crm: AddressBook,
  billing: CreditCard,
  team: UsersThree,
  referrals: Gift,
  imports: DownloadSimple,
  insights: ChartLine,
} satisfies Record<FounderHubPage, NavIcon>
