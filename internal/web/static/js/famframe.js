// FamFrame Client Controller: Live Clock, SSE Sync, Wake Lock, Photo Screensaver & Night Sleep Mode
(function () {
  if ('serviceWorker' in navigator) {
    window.addEventListener('load', () => {
      navigator.serviceWorker.register('/static/sw.js').catch(() => {});
    });
  }

  window.famFrameApp = function (cfg) {
    return {
      timezone: cfg.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone,
      clock24h: Boolean(cfg.clock24h),
      screensaverMinutes: Number(cfg.screensaverMinutes || 0),
      screensaverIntervalSec: Math.max(5, Number(cfg.screensaverIntervalSec || 15)),
      screensaverFit: cfg.screensaverFit || 'blur_fit',
      sleepEnabled: Boolean(cfg.sleepEnabled),
      sleepStart: cfg.sleepStart || '21:30',
      sleepEnd: cfg.sleepEnd || '06:30',
      isKiosk: Boolean(cfg.isKiosk),

      clockText: '',
      dateText: '',
      shortDateText: '',
      isDark: document.documentElement.classList.contains('dark'),
      screensaverOpen: false,
      screensaverPaused: false,
      nightDimOpen: false,
      nightWakeUntil: 0,
      photos: [],
      photoIdx: 0,
      nextEvent: null,
      weather: null,
      sseConnected: false,
      wakeLock: null,

      confirmModal: {
        open: false,
        title: 'Are you sure?',
        message: '',
        confirmText: 'Delete',
        pendingEl: null
      },

      _idleTimer: null,
      _slideTimer: null,
      _es: null,
      _touchStartX: 0,

      init() {
        this.updateClock();
        setInterval(() => this.updateClock(), 1000);
        this.connectSSE();
        this.requestWakeLock();
        this.setupIdleTracking();
        this.setupConfirmInterceptor();

        window.addEventListener('keydown', (e) => {
          if (!this.screensaverOpen) return;
          if (e.key === 'Escape') {
            this.closeScreensaver();
          } else if (e.key === 'ArrowRight') {
            e.preventDefault();
            this.nextPhoto();
          } else if (e.key === 'ArrowLeft') {
            e.preventDefault();
            this.prevPhoto();
          } else if (e.key === ' ' || e.code === 'Space') {
            e.preventDefault();
            this.toggleSlideshowPause();
          }
        });

        document.addEventListener('visibilitychange', () => {
          if (document.visibilityState === 'visible') {
            this.requestWakeLock();
          }
        });

        window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', (e) => {
          if (!localStorage.getItem('famframe-theme')) {
            this.applyDark(e.matches);
          }
        });
      },

      applyDark(dark) {
        this.isDark = Boolean(dark);
        document.documentElement.classList.toggle('dark', this.isDark);
        const meta = document.querySelector('meta[name="theme-color"]');
        if (meta) {
          meta.setAttribute('content', this.isDark ? '#11141A' : '#FAF7F2');
        }
      },

      toggleTheme() {
        const next = !this.isDark;
        localStorage.setItem('famframe-theme', next ? 'dark' : 'light');
        this.applyDark(next);
      },

      setupConfirmInterceptor() {
        document.addEventListener('click', (e) => {
          const trigger = e.target.closest('[data-confirm]');
          if (!trigger) return;
          if (trigger.dataset.confirmApproved === '1') {
            delete trigger.dataset.confirmApproved;
            return;
          }
          e.preventDefault();
          e.stopImmediatePropagation();
          this.confirmModal = {
            open: true,
            title: trigger.dataset.confirmTitle || 'Confirm Action',
            message: trigger.dataset.confirm || 'Are you sure you want to continue?',
            confirmText: trigger.dataset.confirmBtn || 'Delete',
            pendingEl: trigger
          };
        }, true);

        document.addEventListener('keydown', (e) => {
          if (e.key === 'Escape' && this.confirmModal.open) {
            this.cancelConfirm();
          }
        });
      },

      cancelConfirm() {
        this.confirmModal.open = false;
        this.confirmModal.pendingEl = null;
      },

      proceedConfirm() {
        const el = this.confirmModal.pendingEl;
        this.confirmModal.open = false;
        this.confirmModal.pendingEl = null;
        if (!el) return;
        el.dataset.confirmApproved = '1';
        el.click();
      },

      updateClock() {
        const now = new Date();
        try {
          this.clockText = new Intl.DateTimeFormat(this.clock24h ? 'en-GB' : 'en-US', {
            timeZone: this.timezone,
            hour: this.clock24h ? '2-digit' : 'numeric',
            minute: '2-digit',
            hour12: !this.clock24h
          }).format(now);
          this.dateText = new Intl.DateTimeFormat('en-US', {
            timeZone: this.timezone,
            weekday: 'long',
            month: 'short',
            day: 'numeric'
          }).format(now);
          this.shortDateText = new Intl.DateTimeFormat('en-US', {
            timeZone: this.timezone,
            weekday: 'short',
            month: 'short',
            day: 'numeric'
          }).format(now);
        } catch {
          this.clockText = now.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
          this.dateText = now.toLocaleDateString([], { weekday: 'long', month: 'short', day: 'numeric' });
          this.shortDateText = now.toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric' });
        }

        if (this.sleepEnabled && this.isKiosk && Date.now() > this.nightWakeUntil) {
          this.nightDimOpen = this.isInSleepWindow(now);
        } else if (!this.sleepEnabled) {
          this.nightDimOpen = false;
        }
      },

      isInSleepWindow(now) {
        const parseMin = (hhmm) => {
          const [h, m] = (hhmm || '00:00').split(':').map(Number);
          return (h || 0) * 60 + (m || 0);
        };
        let curMin;
        try {
          const parts = new Intl.DateTimeFormat('en-GB', {
            timeZone: this.timezone,
            hour: '2-digit',
            minute: '2-digit',
            hour12: false
          }).formatToParts(now);
          const h = Number(parts.find((p) => p.type === 'hour')?.value || 0);
          const m = Number(parts.find((p) => p.type === 'minute')?.value || 0);
          curMin = h * 60 + m;
        } catch {
          curMin = now.getHours() * 60 + now.getMinutes();
        }
        const start = parseMin(this.sleepStart);
        const end = parseMin(this.sleepEnd);
        if (start === end) return false;
        if (start < end) {
          return curMin >= start && curMin < end;
        }
        return curMin >= start || curMin < end;
      },

      wakeFromNightDim() {
        this.nightDimOpen = false;
        this.nightWakeUntil = Date.now() + 2 * 60 * 1000;
        this.resetIdleTimer();
      },

      connectSSE() {
        if (this._es) this._es.close();
        const es = new EventSource('/events');
        this._es = es;
        es.addEventListener('connected', () => {
          this.sseConnected = true;
        });
        ['calendar', 'chores', 'meals', 'lists', 'photos', 'location', 'bus', 'notes', 'settings'].forEach((topic) => {
          es.addEventListener(topic, () => {
            if (window.htmx) {
              window.htmx.trigger(document.body, 'ff:' + topic);
            }
          });
        });
        es.onerror = () => {
          this.sseConnected = false;
        };
      },

      async requestWakeLock() {
        if (!('wakeLock' in navigator)) return;
        try {
          this.wakeLock = await navigator.wakeLock.request('screen');
        } catch {
          // Ignore silently
        }
      },

      toggleFullscreen() {
        if (!document.fullscreenElement) {
          document.documentElement.requestFullscreen?.().catch(() => {});
        } else {
          document.exitFullscreen?.().catch(() => {});
        }
      },

      setupIdleTracking() {
        const bump = () => {
          if (!this.screensaverOpen) {
            this.resetIdleTimer();
          }
        };
        ['pointerdown', 'keydown', 'touchstart', 'wheel'].forEach((evt) => {
          window.addEventListener(evt, bump, { passive: true });
        });
        this.resetIdleTimer();
      },

      resetIdleTimer() {
        if (this._idleTimer) clearTimeout(this._idleTimer);
        if (this.screensaverMinutes <= 0) return;
        this._idleTimer = setTimeout(() => {
          if (!this.nightDimOpen) {
            this.openScreensaver();
          }
        }, this.screensaverMinutes * 60 * 1000);
      },

      _startSlideTimer() {
        if (this._slideTimer) {
          clearInterval(this._slideTimer);
          this._slideTimer = null;
        }
        if (this.screensaverPaused || !this.photos || this.photos.length <= 1) return;
        this._slideTimer = setInterval(() => {
          this.photoIdx = (this.photoIdx + 1) % this.photos.length;
        }, this.screensaverIntervalSec * 1000);
      },

      async openScreensaver() {
        try {
          const resp = await fetch('/api/screensaver');
          if (resp.ok) {
            const data = await resp.json();
            this.photos = data.photos || [];
            this.nextEvent = data.nextEvent || null;
            this.weather = data.weather || null;
            if (data.intervalSec && Number(data.intervalSec) >= 5) {
              this.screensaverIntervalSec = Number(data.intervalSec);
            }
            if (data.fit) {
              this.screensaverFit = data.fit;
            }
          }
        } catch {
          // fallback
        }
        this.photoIdx = 0;
        this.screensaverPaused = false;
        this.screensaverOpen = true;
        this._startSlideTimer();
      },

      nextPhoto() {
        if (!this.photos || this.photos.length <= 1) return;
        this.photoIdx = (this.photoIdx + 1) % this.photos.length;
        this._startSlideTimer();
      },

      prevPhoto() {
        if (!this.photos || this.photos.length <= 1) return;
        this.photoIdx = (this.photoIdx - 1 + this.photos.length) % this.photos.length;
        this._startSlideTimer();
      },

      toggleSlideshowPause() {
        this.screensaverPaused = !this.screensaverPaused;
        this._startSlideTimer();
      },

      onScreensaverTouchStart(e) {
        if (e.touches && e.touches.length === 1) {
          this._touchStartX = e.touches[0].clientX;
        }
      },

      onScreensaverTouchEnd(e) {
        if (!this._touchStartX || !e.changedTouches || e.changedTouches.length !== 1) return;
        const dx = e.changedTouches[0].clientX - this._touchStartX;
        this._touchStartX = 0;
        if (Math.abs(dx) > 50) {
          if (dx < 0) this.nextPhoto();
          else this.prevPhoto();
        }
      },

      closeScreensaver() {
        this.screensaverOpen = false;
        this.screensaverPaused = false;
        if (this._slideTimer) {
          clearInterval(this._slideTimer);
          this._slideTimer = null;
        }
        this.resetIdleTimer();
      },

      currentPhoto() {
        if (!this.photos || this.photos.length === 0) return null;
        return this.photos[this.photoIdx % this.photos.length];
      }
    };
  };
})();
