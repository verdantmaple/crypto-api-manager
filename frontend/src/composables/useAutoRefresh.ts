import { ref, onMounted, onUnmounted, watch } from 'vue'

export function useAutoRefresh(callback: () => void | Promise<void>, intervalSeconds: number = 30) {
  const interval = ref(intervalSeconds)
  const isActive = ref(true)
  const countdown = ref(intervalSeconds)
  let timer: ReturnType<typeof setInterval> | null = null
  let countdownTimer: ReturnType<typeof setInterval> | null = null

  function start() {
    stop()
    if (interval.value <= 0) return

    countdown.value = interval.value
    timer = setInterval(() => {
      if (isActive.value) {
        callback()
        countdown.value = interval.value
      }
    }, interval.value * 1000)

    countdownTimer = setInterval(() => {
      if (isActive.value && countdown.value > 0) {
        countdown.value--
      }
    }, 1000)
  }

  function stop() {
    if (timer) {
      clearInterval(timer)
      timer = null
    }
    if (countdownTimer) {
      clearInterval(countdownTimer)
      countdownTimer = null
    }
  }

  function setInterval2(seconds: number) {
    interval.value = seconds
    if (seconds > 0) {
      start()
    } else {
      stop()
    }
  }

  function pause() {
    isActive.value = false
  }

  function resume() {
    isActive.value = true
  }

  function refresh() {
    callback()
    countdown.value = interval.value
  }

  watch(interval, (newVal) => {
    if (newVal > 0) {
      start()
    } else {
      stop()
    }
  })

  onMounted(() => {
    if (interval.value > 0) {
      start()
    }
  })

  onUnmounted(() => {
    stop()
  })

  return {
    interval,
    isActive,
    countdown,
    start,
    stop,
    setInterval: setInterval2,
    pause,
    resume,
    refresh,
  }
}
