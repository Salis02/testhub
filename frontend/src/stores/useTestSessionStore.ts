import { create } from 'zustand'
import { Question, TestSession, UserSubmission } from '@/types'
import { sessionsApi } from '@/services/sessions.api'
import { testsApi } from '@/services/tests.api'
import { ApiError, getStoredUserEmail } from '@/services/client'

function isPermanentSubmissionError(err: unknown): boolean {
  return err instanceof ApiError && [400, 401, 403, 404].includes(err.status)
}

interface QueuedSubmission {
  questionId: string
  payload: {
    optionId?: string
    answerText?: string
    isFlagged?: boolean
  }
}

const OFFLINE_QUEUE_KEY = 'testhub_pending_offline_answers'
const SESSION_START_KEY = 'testhub_session_start'

interface StoredOfflineQueue {
  ownerEmail: string | null
  items: QueuedSubmission[]
}

function getOfflineQueue(sessionId: string): QueuedSubmission[] {
  try {
    const raw = localStorage.getItem(`${OFFLINE_QUEUE_KEY}_${sessionId}`)
    if (!raw) return []
    const parsed = JSON.parse(raw) as StoredOfflineQueue | QueuedSubmission[]
    if (Array.isArray(parsed)) {
      return parsed
    }
    const currentEmail = getStoredUserEmail()
    if (parsed.ownerEmail && currentEmail && parsed.ownerEmail !== currentEmail) {
      localStorage.removeItem(`${OFFLINE_QUEUE_KEY}_${sessionId}`)
      return []
    }
    return parsed.items || []
  } catch {
    return []
  }
}

function saveOfflineQueue(sessionId: string, queue: QueuedSubmission[]) {
  try {
    if (queue.length === 0) {
      localStorage.removeItem(`${OFFLINE_QUEUE_KEY}_${sessionId}`)
    } else {
      const payload: StoredOfflineQueue = {
        ownerEmail: getStoredUserEmail(),
        items: queue,
      }
      localStorage.setItem(`${OFFLINE_QUEUE_KEY}_${sessionId}`, JSON.stringify(payload))
    }
  } catch {
    // ignore
  }
}

function enqueueOffline(sessionId: string, item: QueuedSubmission) {
  const queue = getOfflineQueue(sessionId)
  const filtered = queue.filter((q) => q.questionId !== item.questionId)
  filtered.push(item)
  saveOfflineQueue(sessionId, filtered)
}

interface TestSessionState {
  // State
  session: TestSession | null
  questions: Question[]
  currentIndex: number
  submissions: Record<string, UserSubmission>
  secondsLeft: number
  initialDuration: number
  autoSaveStatus: 'Tersinkronisasi' | 'Menyimpan...' | 'Tersimpan' | 'Gagal simpan'
  loading: boolean
  isSubmitting: boolean
  error: string | null

  // Actions
  initSession: (testId: string, searchSessionId?: string | null, email?: string) => Promise<void>
  decrementTimer: () => boolean // returns true if timer reached 0
  setCurrentIndex: (index: number) => void
  selectOption: (optionId: string) => Promise<void>
  setEssayAnswer: (text: string) => Promise<void>
  toggleFlag: () => Promise<void>
  syncOfflineQueue: () => Promise<void>
  finishSession: () => Promise<string> // returns result ID
  resetSession: () => void
}

export const useTestSessionStore = create<TestSessionState>((set, get) => ({
  session: null,
  questions: [],
  currentIndex: 0,
  submissions: {},
  secondsLeft: 0,
  initialDuration: 0,
  autoSaveStatus: 'Tersinkronisasi',
  loading: true,
  isSubmitting: false,
  error: null,

  initSession: async (testId: string, searchSessionId?: string | null, email?: string) => {
    try {
      set({ loading: true, error: null })
      let activeSessionId = searchSessionId
      let createdTestMeta: TestSession['test'] | undefined = undefined
      let sessionStartedAt: string | undefined = undefined

      if (!activeSessionId && testId) {
        const createdSession = await sessionsApi.startTest(testId, email)
        activeSessionId = createdSession.session_id
        createdTestMeta = createdSession.test
        sessionStartedAt = createdSession.started_at
        if (sessionStartedAt) {
          try {
            sessionStorage.setItem(`${SESSION_START_KEY}_${activeSessionId}`, sessionStartedAt)
          } catch {
            // ignore storage errors
          }
        }
      } else if (activeSessionId) {
        try {
          sessionStartedAt = sessionStorage.getItem(`${SESSION_START_KEY}_${activeSessionId}`) || undefined
        } catch {
          // ignore
        }
      }

      if (!activeSessionId) {
        throw new Error('Sesi ujian tidak valid.')
      }

      const sessionQData = await sessionsApi.getSessionQuestions(activeSessionId)
      const qList = sessionQData.questions || []
      if (qList.length === 0) {
        throw new Error('Modul ini belum memiliki butir soal aktif.')
      }

      // Resolve test metadata with multi-tier fallback
      let testMeta = createdTestMeta || sessionQData.test
      if (!testMeta && testId) {
        try {
          const testDetail = await testsApi.getTestById(testId)
          testMeta = {
            id: testDetail.id,
            title: testDetail.title,
            category: testDetail.category,
            duration_minutes: testDetail.duration_minutes,
            total_questions: testDetail.total_questions,
            passing_score_percentage: testDetail.passing_score_percentage,
            require_fullscreen: testDetail.require_fullscreen,
            detect_tab_switch: testDetail.detect_tab_switch,
            block_copy_paste: testDetail.block_copy_paste,
            max_violations: testDetail.max_violations,
          }
        } catch {
          // ignore error to allow fallback below
        }
      }

      const durationMinutes = testMeta?.duration_minutes || sessionQData.duration_minutes || 25
      const finalTest: TestSession['test'] = testMeta || {
        id: testId,
        title: 'Modul Ujian',
        category: 'custom',
        duration_minutes: durationMinutes,
        total_questions: qList.length,
        passing_score_percentage: 65,
      }

      const existingSubs = await sessionsApi.getSubmissions(activeSessionId)

      const sess: TestSession = {
        session_id: activeSessionId,
        test: finalTest,
        started_at: sessionStartedAt || new Date().toISOString(),
        expires_at: new Date(Date.now() + 24 * 3600 * 1000).toISOString(),
      }

      const totalSecs = durationMinutes * 60
      let remainingSecs = totalSecs
      if (sessionStartedAt) {
        const startedMs = Date.parse(sessionStartedAt)
        if (!Number.isNaN(startedMs)) {
          const elapsedSecs = Math.floor((Date.now() - startedMs) / 1000)
          remainingSecs = Math.max(0, Math.min(totalSecs, totalSecs - elapsedSecs))
        }
      }

      set({
        session: sess,
        questions: qList,
        submissions: existingSubs,
        initialDuration: totalSecs,
        secondsLeft: remainingSecs,
        loading: false,
        error: null,
      })

      if (typeof window !== 'undefined') {
        window.addEventListener('online', () => {
          get().syncOfflineQueue()
        })
      }
    } catch (err) {
      set({ loading: false, error: (err as Error).message })
      throw err
    }
  },

  decrementTimer: () => {
    const { secondsLeft } = get()
    if (secondsLeft <= 1) {
      set({ secondsLeft: 0 })
      return true
    }
    set({ secondsLeft: secondsLeft - 1 })
    return false
  },

  setCurrentIndex: (index: number) => {
    const { questions } = get()
    if (index >= 0 && index < questions.length) {
      set({ currentIndex: index })
    }
  },

  selectOption: async (optionId: string) => {
    const { session, questions, currentIndex, submissions } = get()
    if (!session || questions.length === 0) return

    const currentQ = questions[currentIndex]
    const updated = {
      ...submissions,
      [currentQ.id]: {
        ...submissions[currentQ.id],
        question_id: currentQ.id,
        selected_option_id: optionId,
      },
    }

    set({ submissions: updated, autoSaveStatus: 'Menyimpan...' })

    try {
      await sessionsApi.submitAnswer(session.session_id, currentQ.id, { optionId })
      set({ autoSaveStatus: 'Tersimpan' })
    } catch (err) {
      if (!isPermanentSubmissionError(err)) {
        enqueueOffline(session.session_id, { questionId: currentQ.id, payload: { optionId } })
      }
      set({ autoSaveStatus: 'Gagal simpan' })
    }
  },

  setEssayAnswer: async (text: string) => {
    const { session, questions, currentIndex, submissions } = get()
    if (!session || questions.length === 0) return

    const currentQ = questions[currentIndex]
    const updated = {
      ...submissions,
      [currentQ.id]: {
        ...submissions[currentQ.id],
        question_id: currentQ.id,
        answer_text: text,
      },
    }

    set({ submissions: updated, autoSaveStatus: 'Menyimpan...' })

    try {
      await sessionsApi.submitAnswer(session.session_id, currentQ.id, { answerText: text })
      set({ autoSaveStatus: 'Tersimpan' })
    } catch (err) {
      if (!isPermanentSubmissionError(err)) {
        enqueueOffline(session.session_id, { questionId: currentQ.id, payload: { answerText: text } })
      }
      set({ autoSaveStatus: 'Gagal simpan' })
    }
  },

  toggleFlag: async () => {
    const { session, questions, currentIndex, submissions } = get()
    if (!session || questions.length === 0) return

    const currentQ = questions[currentIndex]
    const curFlag = !!submissions[currentQ.id]?.is_flagged
    const nextFlag = !curFlag

    const updated = {
      ...submissions,
      [currentQ.id]: {
        ...submissions[currentQ.id],
        question_id: currentQ.id,
        is_flagged: nextFlag,
      },
    }

    set({ submissions: updated, autoSaveStatus: 'Menyimpan...' })

    try {
      await sessionsApi.submitAnswer(session.session_id, currentQ.id, { isFlagged: nextFlag })
      set({ autoSaveStatus: 'Tersimpan' })
    } catch (err) {
      if (!isPermanentSubmissionError(err)) {
        enqueueOffline(session.session_id, { questionId: currentQ.id, payload: { isFlagged: nextFlag } })
      }
      set({ autoSaveStatus: 'Gagal simpan' })
    }
  },

  syncOfflineQueue: async () => {
    const { session } = get()
    if (!session) return

    const queue = getOfflineQueue(session.session_id)
    if (queue.length === 0) return

    set({ autoSaveStatus: 'Menyimpan...' })
    const remaining: QueuedSubmission[] = []

    for (const item of queue) {
      try {
        await sessionsApi.submitAnswer(session.session_id, item.questionId, item.payload)
      } catch (err) {
        if (!isPermanentSubmissionError(err)) {
          remaining.push(item)
        }
      }
    }

    saveOfflineQueue(session.session_id, remaining)
    if (remaining.length === 0) {
      set({ autoSaveStatus: 'Tersimpan' })
    } else {
      set({ autoSaveStatus: 'Gagal simpan' })
    }
  },

  finishSession: async () => {
    const { session, initialDuration, secondsLeft } = get()
    if (!session) throw new Error('Tidak ada sesi ujian aktif.')

    try {
      set({ isSubmitting: true })
      // Flush any pending offline queue before finalizing
      await get().syncOfflineQueue()

      const timeSpent = Math.max(1, initialDuration - secondsLeft)
      const res = await sessionsApi.finishTest(session.session_id, timeSpent)
      saveOfflineQueue(session.session_id, [])
      try {
        sessionStorage.removeItem(`${SESSION_START_KEY}_${session.session_id}`)
      } catch {
        // ignore
      }
      set({ isSubmitting: false })
      return res.id
    } catch (err) {
      set({ isSubmitting: false })
      throw err
    }
  },

  resetSession: () => {
    set({
      session: null,
      questions: [],
      currentIndex: 0,
      submissions: {},
      secondsLeft: 0,
      initialDuration: 0,
      autoSaveStatus: 'Tersinkronisasi',
      loading: true,
      isSubmitting: false,
      error: null,
    })
  },
}))
