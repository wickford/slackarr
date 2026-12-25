/* Google Calendar-style weekly scheduler for slackarr */
(function () {
  'use strict';

  const PX_PER_HOUR = 48;
  const SNAP_MIN = 15;
  const GRID_HEIGHT = 24 * PX_PER_HOUR; // 1152px
  const DOW_SHORT = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
  const DOW_NAMES = ['sunday', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday'];
  const MONTH_NAMES = [
    'January', 'February', 'March', 'April', 'May', 'June',
    'July', 'August', 'September', 'October', 'November', 'December'
  ];
  const MONTH_SHORT = [
    'Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun',
    'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'
  ];

  // Civil-date helpers (noon local time avoids UTC/DST off-by-one shifts)
  function parseYMD(str) {
    const parts = String(str || '').split('-').map(Number);
    if (parts.length !== 3 || parts.some(isNaN)) {
      const now = new Date();
      return new Date(now.getFullYear(), now.getMonth(), now.getDate(), 12, 0, 0, 0);
    }
    return new Date(parts[0], parts[1] - 1, parts[2], 12, 0, 0, 0);
  }

  function formatYMD(d) {
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }

  function addDays(ymd, delta) {
    const d = parseYMD(ymd);
    d.setDate(d.getDate() + delta);
    return formatYMD(d);
  }

  function startOfWeekSun(ymd) {
    const d = parseYMD(ymd);
    d.setDate(d.getDate() - d.getDay());
    return formatYMD(d);
  }

  function formatWeekRange(weekStartYMD) {
    const s = parseYMD(weekStartYMD);
    const e = parseYMD(addDays(weekStartYMD, 6));
    if (s.getFullYear() !== e.getFullYear()) {
      return `${MONTH_SHORT[s.getMonth()]} ${s.getDate()}, ${s.getFullYear()} – ${MONTH_SHORT[e.getMonth()]} ${e.getDate()}, ${e.getFullYear()}`;
    }
    if (s.getMonth() !== e.getMonth()) {
      return `${MONTH_SHORT[s.getMonth()]} ${s.getDate()} – ${MONTH_SHORT[e.getMonth()]} ${e.getDate()}, ${s.getFullYear()}`;
    }
    return `${MONTH_SHORT[s.getMonth()]} ${s.getDate()} – ${e.getDate()}, ${s.getFullYear()}`;
  }

  function toMinutes(hhmm) {
    const [h, m] = String(hhmm || '00:00').split(':').map(Number);
    return (isNaN(h) || isNaN(m)) ? 0 : Math.max(0, Math.min(1440, h * 60 + m));
  }

  function toHHMM(mins) {
    const clamped = Math.max(0, Math.min(1440, Math.round(mins)));
    if (clamped === 1440) return '24:00';
    return `${String(Math.floor(clamped / 60)).padStart(2, '0')}:${String(clamped % 60).padStart(2, '0')}`;
  }

  function format12h(mins) {
    if (mins === 1440 || mins === 0) return '12:00 AM';
    const h = Math.floor(mins / 60);
    const m = mins % 60;
    return `${h % 12 || 12}:${String(m).padStart(2, '0')} ${h >= 12 ? 'PM' : 'AM'}`;
  }

  function formatShortTime(mins) {
    if (mins === 1440 || mins === 0) return '12 AM';
    const h = Math.floor(mins / 60);
    const m = mins % 60;
    const suffix = h >= 12 ? 'PM' : 'AM';
    return m === 0 ? `${h % 12 || 12} ${suffix}` : `${h % 12 || 12}:${String(m).padStart(2, '0')} ${suffix}`;
  }

  function formatDuration(mins) {
    const h = Math.floor(mins / 60);
    const m = mins % 60;
    if (h === 0) return `${m}m`;
    return m === 0 ? `${h}h` : `${h}h ${m}m`;
  }

  function snapMin(mins, minVal = 0, maxVal = 1440) {
    return Math.max(minVal, Math.min(maxVal, Math.round(mins / SNAP_MIN) * SNAP_MIN));
  }

  function genId() {
    if (window.crypto && typeof window.crypto.randomUUID === 'function') {
      return 'blk-' + window.crypto.randomUUID().slice(0, 12);
    }
    return 'blk-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 8);
  }

  // Reconcile a new or edited block against existing blocks on the same date:
  // 1) Carve/split any overlapping opposite-type blocks around target.
  // 2) Sort same-type blocks with target and merge overlapping or contiguous
  //    same-note intervals in a single linear pass.
  function reconcileBlocks(existingBlocks, target, excludeId = null) {
    const tStart = toMinutes(target.start);
    const tEnd = toMinutes(target.end);
    const tNote = (target.note || '').trim();
    const tType = target.type;

    const otherDays = [];
    const opposite = [];
    const same = [{
      id: target.id || genId(),
      date: target.date,
      s: tStart,
      e: tEnd,
      type: tType,
      note: tNote,
      isTarget: true,
    }];

    for (const b of existingBlocks) {
      if (excludeId && b.id === excludeId) continue;
      if (b.date !== target.date) {
        otherDays.push({ ...b });
        continue;
      }
      const s = toMinutes(b.start);
      const e = toMinutes(b.end);
      const note = (b.note || '').trim();
      if (b.type !== tType) {
        if (e <= tStart || s >= tEnd) {
          opposite.push({ id: b.id, date: b.date, start: toHHMM(s), end: toHHMM(e), type: b.type, note });
        } else {
          if (s < tStart) opposite.push({ id: genId(), date: b.date, start: toHHMM(s), end: toHHMM(tStart), type: b.type, note });
          if (e > tEnd) opposite.push({ id: genId(), date: b.date, start: toHHMM(tEnd), end: toHHMM(e), type: b.type, note });
        }
      } else {
        same.push({ id: b.id, date: b.date, s, e, type: b.type, note, isTarget: false });
      }
    }

    same.sort((a, b) => a.s - b.s || a.e - b.e);
    const mergedSame = [];
    for (const cur of same) {
      const prev = mergedSame[mergedSame.length - 1];
      if (!prev) {
        mergedSame.push(cur);
        continue;
      }
      const overlaps = cur.s < prev.e;
      const touchesSameNote = cur.s === prev.e && prev.note === cur.note;
      if (overlaps || touchesSameNote) {
        prev.e = Math.max(prev.e, cur.e);
        if (cur.isTarget) {
          prev.id = cur.id;
          prev.note = cur.note || prev.note;
          prev.isTarget = true;
        } else if (!prev.note && cur.note) {
          prev.note = cur.note;
        }
      } else {
        mergedSame.push(cur);
      }
    }

    const combined = otherDays.concat(
      opposite,
      mergedSame.map(b => ({
        id: b.id,
        date: b.date,
        start: toHHMM(b.s),
        end: toHHMM(b.e),
        type: b.type,
        note: b.note,
      }))
    );
    combined.sort((a, b) =>
      a.date.localeCompare(b.date) ||
      a.start.localeCompare(b.start) ||
      a.end.localeCompare(b.end) ||
      a.type.localeCompare(b.type)
    );
    return combined;
  }

  // Project workspace recurring Window onto a specific civil date YYYY-MM-DD
  function recurringBandsForDate(scheduleWin, ymd) {
    if (scheduleWin && scheduleWin.manual_only) return [];
    if (!scheduleWin || (!scheduleWin.active_days?.length && !scheduleWin.start_time && !scheduleWin.end_time)) {
      return [{ start: 0, end: 1440, label: '24/7' }];
    }
    const activeSet = new Set(scheduleWin.active_days || []);
    const sMin = toMinutes(scheduleWin.start_time || '00:00');
    const eMin = toMinutes(scheduleWin.end_time || '23:59');
    const todayName = DOW_NAMES[parseYMD(ymd).getDay()];
    const prevName = DOW_NAMES[parseYMD(addDays(ymd, -1)).getDay()];
    const allowDay = name => activeSet.size === 0 || activeSet.has(name);

    const bands = [];
    if (eMin < sMin) {
      if (allowDay(prevName) && eMin > 0) bands.push({ start: 0, end: eMin, label: 'Recurring' });
      if (allowDay(todayName) && sMin < 1440) bands.push({ start: sMin, end: 1440, label: 'Recurring' });
    } else if (allowDay(todayName) && eMin > sMin) {
      bands.push({ start: sMin, end: eMin, label: 'Recurring' });
    }
    return bands;
  }

  function buildTimeOptions(allowEndOfDay, includeValue) {
    const vals = [];
    const min = allowEndOfDay ? 15 : 0;
    const max = allowEndOfDay ? 1440 : 1425;
    for (let m = min; m <= max; m += 15) vals.push(m);
    if (includeValue) {
      const iv = toMinutes(includeValue);
      if (!vals.includes(iv) && iv >= min && iv <= max) {
        vals.push(iv);
        vals.sort((a, b) => a - b);
      }
    }
    return vals.map(m => {
      const v = toHHMM(m);
      const label = m === 1440 ? '12:00 AM (End of day)' : format12h(m);
      return `<option value="${v}">${label}</option>`;
    }).join('');
  }

  const GUTTER_HTML = Array.from({ length: 23 }, (_, i) => {
    const hour = i + 1;
    const label = hour < 12 ? `${hour} AM` : hour === 12 ? '12 PM' : `${hour - 12} PM`;
    return `<span class="cal-hour-label" style="top:${hour * PX_PER_HOUR}px">${label}</span>`;
  }).join('');

  class SlackarrCalendar {
    constructor(deps) {
      this.deps = deps; // { api, escapeHTML, getState, refreshState, showToast, openScheduleModal, openAddModal }
      this.esc = deps.escapeHTML || (s => String(s ?? ''));
      this.selectedTeam = null;
      this.paintMode = 'online'; // 'online' | 'offline'
      this.todayYMD = formatYMD(new Date());
      this.weekStart = startOfWeekSun(this.todayYMD);
      this.miniYear = parseYMD(this.todayYMD).getFullYear();
      this.miniMonth = parseYMD(this.todayYMD).getMonth();

      this.localBlocksByTeam = new Map();
      this.undoStacks = new Map();
      this.savingTeams = new Set();
      this.pendingSaveTeams = new Set();
      this.syncState = 'saved';
      this.hasAutoScrolled = false;
      this.shellMounted = false;
      this.lastWsSelectKey = '';
      this.els = null;
      this.drag = null;
      this.modalState = null;

      this.root = document.getElementById('view-calendar');
      this.modal = document.getElementById('modal-cal-block');

      this.bindRootDelegation();
      this.bindModal();
      this.bindGlobalEvents();
    }

    isActive() {
      return !this.root.classList.contains('hidden');
    }

    isBusy() {
      return Boolean(this.drag) || this.savingTeams.size > 0 || this.pendingSaveTeams.size > 0;
    }

    selectWorkspace(teamId) {
      if (teamId) this.selectedTeam = teamId;
      this.render();
    }

    onTabOpened() {
      this.render();
      if (!this.hasAutoScrolled && this.els?.bodyScroll) {
        this.els.bodyScroll.scrollTop = Math.round(7.5 * PX_PER_HOUR);
        this.hasAutoScrolled = true;
      }
      this.syncHeaderScrollbarPadding();
    }

    onStateUpdate(state) {
      if (!state) return;
      if (state.server_date) {
        const wasInitial = this.todayYMD !== state.server_date && !this.hasAutoScrolled;
        this.todayYMD = state.server_date;
        if (wasInitial) {
          this.weekStart = startOfWeekSun(this.todayYMD);
          const d = parseYMD(this.todayYMD);
          this.miniYear = d.getFullYear();
          this.miniMonth = d.getMonth();
        }
      }

      const list = state.workspaces || [];
      if (!this.selectedTeam || !list.some(w => w.team_id === this.selectedTeam)) {
        this.selectedTeam = list.length ? list[0].team_id : null;
      }

      for (const ws of list) {
        const busyThis = (this.drag && this.drag.teamId === ws.team_id) ||
          this.savingTeams.has(ws.team_id) ||
          this.pendingSaveTeams.has(ws.team_id);
        if (!busyThis) {
          this.localBlocksByTeam.set(ws.team_id, (ws.calendar || []).map(b => ({ ...b })));
        }
      }

      if (this.isActive() && !this.drag) {
        this.render();
      }
    }

    currentWorkspace() {
      const list = this.deps.getState()?.workspaces || [];
      return list.find(w => w.team_id === this.selectedTeam) || list[0] || null;
    }

    getBlocks(teamId) {
      return this.localBlocksByTeam.get(teamId) || [];
    }

    pushUndo(teamId, snapshot) {
      let stack = this.undoStacks.get(teamId);
      if (!stack) {
        stack = [];
        this.undoStacks.set(teamId, stack);
      }
      stack.push(snapshot.map(b => ({ ...b })));
      if (stack.length > 30) stack.shift();
    }

    commitBlocks(teamId, nextBlocks, { recordUndo = true, toast = '' } = {}) {
      if (recordUndo) this.pushUndo(teamId, this.getBlocks(teamId));
      this.localBlocksByTeam.set(teamId, nextBlocks.map(b => ({ ...b })));
      this.render();
      if (toast) this.deps.showToast(toast);
      this.persistTeam(teamId);
    }

    async persistTeam(teamId) {
      if (this.savingTeams.has(teamId)) {
        this.pendingSaveTeams.add(teamId);
        return;
      }
      this.savingTeams.add(teamId);
      this.syncState = 'saving';
      this.updateSyncBadge();

      try {
        while (true) {
          this.pendingSaveTeams.delete(teamId);
          const payload = this.getBlocks(teamId).map(b => ({
            id: b.id, date: b.date, start: b.start, end: b.end, type: b.type, note: b.note || '',
          }));
          const res = await this.deps.api(
            'PUT',
            `/api/workspaces/${encodeURIComponent(teamId)}/calendar`,
            { blocks: payload }
          );
          if (!this.pendingSaveTeams.has(teamId)) {
            if (Array.isArray(res.blocks)) {
              this.localBlocksByTeam.set(teamId, res.blocks.map(b => ({ ...b })));
            }
            break;
          }
        }
        this.syncState = 'saved';
      } catch (err) {
        this.syncState = 'error';
        this.deps.showToast(`Calendar save failed: ${err.message}`, true);
      } finally {
        this.savingTeams.delete(teamId);
        this.updateSyncBadge();
        if (!this.drag) this.render();
        if (this.syncState === 'saved') this.deps.refreshState(false).catch(() => {});
      }
    }

    updateSyncBadge() {
      const el = this.els?.syncStatus;
      if (!el) return;
      el.classList.remove('saving', 'error');
      if (this.syncState === 'saving') {
        el.textContent = 'Saving...';
        el.classList.add('saving');
      } else if (this.syncState === 'error') {
        el.textContent = 'Save failed · Retry';
        el.classList.add('error');
      } else {
        el.textContent = 'Synced';
      }
    }

    // Fast class-only paint mode switch — avoids tearing down the calendar DOM
    setPaintMode(mode) {
      if (mode !== 'online' && mode !== 'offline') return;
      this.paintMode = mode;
      if (!this.shellMounted || !this.els) return;
      this.els.modeOnline.classList.toggle('active-online', mode === 'online');
      this.els.modeOffline.classList.toggle('active-offline', mode === 'offline');
      const tip = `Toggle all-day ${mode === 'online' ? 'Keep Online' : 'Keep Offline'}`;
      this.els.dayHeaders.querySelectorAll('[data-allday]').forEach(btn => { btn.title = tip; });
      this.els.timeGrid.querySelectorAll('.cal-block').forEach(el => {
        el.classList.toggle('crosshair-carve', el.dataset.blockType !== mode);
      });
    }

    undo() {
      const ws = this.currentWorkspace();
      if (!ws) return;
      const stack = this.undoStacks.get(ws.team_id);
      if (!stack || stack.length === 0) return;
      this.commitBlocks(ws.team_id, stack.pop(), { recordUndo: false, toast: 'Undid last calendar change' });
    }

    navigateWeek(deltaWeeks) {
      this.weekStart = addDays(this.weekStart, deltaWeeks * 7);
      const mid = parseYMD(addDays(this.weekStart, 3));
      this.miniYear = mid.getFullYear();
      this.miniMonth = mid.getMonth();
      this.render();
    }

    goToday() {
      this.jumpToDate(this.todayYMD);
    }

    jumpToDate(ymd) {
      this.weekStart = startOfWeekSun(ymd);
      const d = parseYMD(ymd);
      this.miniYear = d.getFullYear();
      this.miniMonth = d.getMonth();
      this.render();
    }

    copyWeekToNext() {
      const ws = this.currentWorkspace();
      if (!ws) return;
      const weekDates = new Set(Array.from({ length: 7 }, (_, i) => addDays(this.weekStart, i)));
      const current = this.getBlocks(ws.team_id);
      const sourceBlocks = current.filter(b => weekDates.has(b.date));
      if (sourceBlocks.length === 0) {
        this.deps.showToast('No calendar blocks in this week to copy');
        return;
      }
      let next = current.map(b => ({ ...b }));
      for (const b of sourceBlocks) {
        next = reconcileBlocks(next, {
          id: genId(),
          date: addDays(b.date, 7),
          start: b.start,
          end: b.end,
          type: b.type,
          note: b.note || '',
        });
      }
      this.weekStart = addDays(this.weekStart, 7);
      const mid = parseYMD(addDays(this.weekStart, 3));
      this.miniYear = mid.getFullYear();
      this.miniMonth = mid.getMonth();
      this.commitBlocks(ws.team_id, next, {
        toast: `Copied ${sourceBlocks.length} block${sourceBlocks.length === 1 ? '' : 's'} to next week`
      });
    }

    clearThisWeek() {
      const ws = this.currentWorkspace();
      if (!ws) return;
      const weekDates = new Set(Array.from({ length: 7 }, (_, i) => addDays(this.weekStart, i)));
      const current = this.getBlocks(ws.team_id);
      const inWeek = current.filter(b => weekDates.has(b.date));
      if (inWeek.length === 0) {
        this.deps.showToast('No calendar blocks in this week to clear');
        return;
      }
      this.commitBlocks(ws.team_id, current.filter(b => !weekDates.has(b.date)), {
        toast: `Cleared ${inWeek.length} block${inWeek.length === 1 ? '' : 's'} from this week (Undo available)`
      });
    }

    exportJSON() {
      const ws = this.currentWorkspace();
      if (!ws) return;
      const blocks = this.getBlocks(ws.team_id);
      const json = JSON.stringify({
        workspace: ws.name,
        team_id: ws.team_id,
        timezone: this.deps.getState()?.timezone || 'UTC',
        exported_at: new Date().toISOString(),
        blocks,
      }, null, 2);
      const url = URL.createObjectURL(new Blob([json], { type: 'application/json' }));
      const a = document.createElement('a');
      const slug = (ws.name || 'workspace').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'workspace';
      a.href = url;
      a.download = `slackarr-${slug}-calendar.json`;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      this.deps.showToast(`Exported ${blocks.length} calendar block${blocks.length === 1 ? '' : 's'} as JSON`);
    }

    toggleAllDay(ymd) {
      const ws = this.currentWorkspace();
      if (!ws) return;
      const blocks = this.getBlocks(ws.team_id);
      const existingFull = blocks.find(b => b.date === ymd && b.start === '00:00' && b.end === '24:00');
      if (existingFull && existingFull.type === this.paintMode) {
        this.commitBlocks(ws.team_id, blocks.filter(b => b.id !== existingFull.id), {
          toast: `Removed all-day block on ${ymd}`
        });
        return;
      }
      const next = reconcileBlocks(blocks, {
        id: genId(),
        date: ymd,
        start: '00:00',
        end: '24:00',
        type: this.paintMode,
        note: this.paintMode === 'offline' ? 'All day off' : 'All day online',
      });
      this.commitBlocks(ws.team_id, next, {
        toast: `Set ${ymd} to ${this.paintMode === 'online' ? 'Keep Online' : 'Keep Offline'} all day`
      });
    }

    deleteBlock(blockId) {
      const ws = this.currentWorkspace();
      if (!ws) return;
      const blocks = this.getBlocks(ws.team_id);
      const next = blocks.filter(b => b.id !== blockId);
      if (next.length === blocks.length) return;
      this.commitBlocks(ws.team_id, next, { toast: 'Block deleted' });
    }

    syncHeaderScrollbarPadding() {
      const scroller = this.els?.bodyScroll;
      const headers = this.els?.dayHeaders;
      if (!scroller || !headers) return;
      headers.style.paddingRight = `${Math.max(0, scroller.offsetWidth - scroller.clientWidth)}px`;
    }

    // Mount the static calendar chrome once; subsequent renders only patch dynamic slots
    ensureShell() {
      if (this.shellMounted) return;
      this.root.innerHTML = `
        <div class="cal-root">
          <div class="cal-toolbar">
            <div class="cal-toolbar-group">
              <button type="button" class="btn btn-sm" id="cal-btn-today">Today</button>
              <div class="cal-nav-arrows">
                <button type="button" id="cal-btn-prev" aria-label="Previous week" title="Previous week">&lsaquo;</button>
                <button type="button" id="cal-btn-next" aria-label="Next week" title="Next week">&rsaquo;</button>
              </div>
              <h2 class="cal-range-title tabular" id="cal-range-title"></h2>
            </div>

            <div class="cal-mode-switch" role="group" aria-label="Calendar paint mode">
              <button type="button" class="cal-mode-btn" id="cal-mode-online" data-paint-mode="online" title="Shortcut: 1">
                <span class="cal-swatch cal-swatch-online"></span>
                Keep Online
              </button>
              <button type="button" class="cal-mode-btn" id="cal-mode-offline" data-paint-mode="offline" title="Shortcut: 2">
                <span class="cal-swatch cal-swatch-offline"></span>
                Keep Offline
              </button>
            </div>

            <div class="cal-toolbar-group">
              <span id="cal-ws-slot"></span>
              <button type="button" class="btn btn-sm" id="cal-btn-undo" title="Undo (Ctrl+Z)">Undo</button>
              <span id="cal-sync-status" class="cal-sync-pill">Synced</span>
            </div>
          </div>

          <div class="cal-workspace">
            <aside class="cal-sidebar">
              <div class="cal-side-card cal-mini">
                <div class="cal-mini-head">
                  <span class="cal-mini-title" id="cal-mini-title"></span>
                  <div class="cal-mini-nav">
                    <button type="button" id="cal-mini-prev" aria-label="Previous month">&lsaquo;</button>
                    <button type="button" id="cal-mini-next" aria-label="Next month">&rsaquo;</button>
                  </div>
                </div>
                <div class="cal-mini-weekdays">
                  <span>S</span><span>M</span><span>T</span><span>W</span><span>T</span><span>F</span><span>S</span>
                </div>
                <div class="cal-mini-grid" id="cal-mini-grid"></div>
              </div>

              <div class="cal-side-card">
                <div class="cal-rule-row">
                  <div style="min-width:0;">
                    <div class="cal-rule-label">Base Recurring Rule</div>
                    <div class="cal-rule-value" id="cal-rule-value"></div>
                  </div>
                  <button type="button" class="cal-link-btn" id="cal-edit-rule">Edit</button>
                </div>
                <div class="cal-legend">
                  <div class="cal-legend-item">
                    <span class="cal-swatch cal-swatch-online"></span>
                    <span><strong>Keep Online</strong> · forces Slack green</span>
                  </div>
                  <div class="cal-legend-item">
                    <span class="cal-swatch cal-swatch-offline"></span>
                    <span><strong>Keep Offline</strong> · overrides &amp; splits</span>
                  </div>
                  <div class="cal-legend-item">
                    <span class="cal-swatch cal-swatch-recurring"></span>
                    <span><strong>Recurring</strong> · default base hours</span>
                  </div>
                </div>
                <p class="cal-tip">
                  Drag on any day to paint in 15-min steps. Drag a red Offline block across an Online block to carve a break. Drag edges to resize, or click a block to edit.
                </p>
              </div>

              <div class="cal-side-card">
                <div class="cal-tools-stack">
                  <button type="button" class="btn btn-sm" id="cal-copy-next">Copy Week &rarr; Next Week</button>
                  <button type="button" class="btn btn-sm btn-ghost-danger" id="cal-clear-week">Clear This Week (0)</button>
                  <button type="button" class="btn btn-sm" id="cal-export-json">Export Schedule JSON</button>
                </div>
                <div class="cal-tz-footer tabular">
                  <span>Timezone</span>
                  <strong id="cal-tz-value"></strong>
                </div>
              </div>
            </aside>

            <div class="cal-main">
              <div class="cal-scroll-x">
                <div class="cal-grid-frame">
                  <div class="cal-day-headers" id="cal-day-headers"></div>
                  <div class="cal-body-scroll" id="cal-body-scroll">
                    <div class="cal-time-grid" id="cal-time-grid"></div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>`;

      this.els = {
        rangeTitle: document.getElementById('cal-range-title'),
        modeOnline: document.getElementById('cal-mode-online'),
        modeOffline: document.getElementById('cal-mode-offline'),
        wsSlot: document.getElementById('cal-ws-slot'),
        undoBtn: document.getElementById('cal-btn-undo'),
        syncStatus: document.getElementById('cal-sync-status'),
        miniTitle: document.getElementById('cal-mini-title'),
        miniGrid: document.getElementById('cal-mini-grid'),
        ruleValue: document.getElementById('cal-rule-value'),
        clearBtn: document.getElementById('cal-clear-week'),
        tzValue: document.getElementById('cal-tz-value'),
        dayHeaders: document.getElementById('cal-day-headers'),
        bodyScroll: document.getElementById('cal-body-scroll'),
        timeGrid: document.getElementById('cal-time-grid'),
      };
      this.shellMounted = true;
      this.lastWsSelectKey = '';
    }

    render() {
      const st = this.deps.getState();
      const list = st?.workspaces || [];

      if (list.length === 0) {
        this.shellMounted = false;
        this.els = null;
        this.root.innerHTML = `
          <div class="card empty-state">
            <h3>Add a workspace to use the Calendar</h3>
            <p>Once you connect a Slack workspace, you can navigate weeks and click &amp; drag Keep Online and Keep Offline blocks right on the calendar.</p>
            <button type="button" class="btn btn-primary" id="cal-empty-add">+ Add Workspace</button>
          </div>`;
        return;
      }

      this.ensureShell();

      const ws = this.currentWorkspace();
      const blocks = this.getBlocks(ws.team_id);
      const undoCount = (this.undoStacks.get(ws.team_id) || []).length;
      const weekDates = Array.from({ length: 7 }, (_, i) => addDays(this.weekStart, i));
      const weekDateSet = new Set(weekDates);

      const blocksByDate = new Map();
      for (const b of blocks) {
        let arr = blocksByDate.get(b.date);
        if (!arr) {
          arr = [];
          blocksByDate.set(b.date, arr);
        }
        arr.push(b);
      }

      // Toolbar updates
      this.els.rangeTitle.textContent = formatWeekRange(this.weekStart);
      this.els.modeOnline.classList.toggle('active-online', this.paintMode === 'online');
      this.els.modeOffline.classList.toggle('active-offline', this.paintMode === 'offline');
      this.els.undoBtn.disabled = undoCount === 0;
      this.updateSyncBadge();

      const wsKey = `${ws.team_id}|` + list.map(w => `${w.team_id}:${w.name}`).join(',');
      if (wsKey !== this.lastWsSelectKey) {
        this.lastWsSelectKey = wsKey;
        if (list.length > 1) {
          const opts = list.map(w =>
            `<option value="${this.esc(w.team_id)}" ${w.team_id === ws.team_id ? 'selected' : ''}>${this.esc(w.name)}</option>`
          ).join('');
          this.els.wsSlot.innerHTML = `<select id="cal-ws-select" class="cal-ws-select" aria-label="Workspace">${opts}</select>`;
        } else {
          this.els.wsSlot.innerHTML = `<span class="badge badge-muted">${this.esc(ws.name)}</span>`;
        }
      }

      // Mini-month sidebar
      this.els.miniTitle.textContent = `${MONTH_NAMES[this.miniMonth]} ${this.miniYear}`;
      const firstOfMonth = new Date(this.miniYear, this.miniMonth, 1, 12, 0, 0, 0);
      const gridStart = addDays(formatYMD(firstOfMonth), -firstOfMonth.getDay());
      this.els.miniGrid.innerHTML = Array.from({ length: 42 }, (_, idx) => {
        const ymd = addDays(gridStart, idx);
        const d = parseYMD(ymd);
        const otherMonth = d.getMonth() !== this.miniMonth;
        const inWeek = weekDateSet.has(ymd);
        const isToday = ymd === this.todayYMD;
        const dayBlocks = blocksByDate.get(ymd) || [];
        const hasOnline = dayBlocks.some(b => b.type === 'online');
        const hasOffline = dayBlocks.some(b => b.type === 'offline');
        const cls = [
          'cal-mini-cell',
          otherMonth ? 'other-month' : '',
          inWeek ? 'in-week' : '',
          inWeek && idx % 7 === 0 ? 'week-start' : '',
          inWeek && idx % 7 === 6 ? 'week-end' : '',
          isToday ? 'is-today' : '',
        ].filter(Boolean).join(' ');
        const dots = (hasOnline || hasOffline)
          ? `<span class="cal-mini-dots">${hasOnline ? '<span style="background:var(--success)"></span>' : ''}${hasOffline ? '<span style="background:var(--error)"></span>' : ''}</span>`
          : '';
        return `<button type="button" class="${cls}" data-mini-date="${ymd}" title="${ymd}"><span class="cal-mini-num">${d.getDate()}</span>${dots}</button>`;
      }).join('');

      // Sidebar rule & tools
      const weekCount = weekDates.reduce((acc, ymd) => acc + (blocksByDate.get(ymd)?.length || 0), 0);
      this.els.ruleValue.textContent = ws.schedule_label;
      this.els.clearBtn.textContent = `Clear This Week (${weekCount})`;
      this.els.clearBtn.disabled = weekCount === 0;
      this.els.tzValue.textContent = st?.timezone || 'UTC';

      // Day headers + All-day toggles
      const allDayTip = `Toggle all-day ${this.paintMode === 'online' ? 'Keep Online' : 'Keep Offline'}`;
      this.els.dayHeaders.innerHTML = `<div class="cal-gutter-head">All day</div>` + weekDates.map((ymd, idx) => {
        const d = parseYMD(ymd);
        const isToday = ymd === this.todayYMD;
        const fullBlock = (blocksByDate.get(ymd) || []).find(b => b.start === '00:00' && b.end === '24:00');
        let allDayCls = 'cal-allday-btn';
        let allDayText = '+ All day';
        if (fullBlock) {
          allDayCls += fullBlock.type === 'online' ? ' allday-online' : ' allday-offline';
          allDayText = fullBlock.note || (fullBlock.type === 'online' ? 'All day online' : 'All day offline');
        }
        return `
          <div class="cal-day-head ${isToday ? 'is-today' : ''}">
            <span class="cal-day-dow">${DOW_SHORT[idx]}</span>
            <span class="cal-day-num">${d.getDate()}</span>
            <button type="button" class="${allDayCls}" data-allday="${ymd}" title="${allDayTip}">${this.esc(allDayText)}</button>
          </div>`;
      }).join('');

      // Time grid columns
      const serverMins = typeof st?.server_minutes === 'number'
        ? st.server_minutes
        : (new Date().getHours() * 60 + new Date().getMinutes());

      this.els.timeGrid.innerHTML = `<div class="cal-time-gutter">${GUTTER_HTML}</div>` + weekDates.map(ymd => {
        const isToday = ymd === this.todayYMD;
        const recBands = recurringBandsForDate(ws.schedule, ymd).map(band => {
          const top = (band.start / 60) * PX_PER_HOUR;
          const height = Math.max(12, ((band.end - band.start) / 60) * PX_PER_HOUR);
          return `<div class="cal-recurring-band" style="top:${top}px;height:${height}px">${height >= 26 ? `<span class="cal-recurring-tag">${this.esc(band.label)}</span>` : ''}</div>`;
        }).join('');

        const dayBlocks = (blocksByDate.get(ymd) || []).map(b => {
          const sMin = toMinutes(b.start);
          const eMin = toMinutes(b.end);
          const dur = Math.max(15, eMin - sMin);
          const top = (sMin / 60) * PX_PER_HOUR;
          const height = Math.max(18, (dur / 60) * PX_PER_HOUR);
          const compact = dur <= 30;
          const title = b.note ? b.note : (b.type === 'online' ? 'Keep Online' : 'Keep Offline');
          const timeRange = `${formatShortTime(sMin)} – ${formatShortTime(eMin)}`;
          const cls = [
            'cal-block',
            b.type,
            compact ? 'compact' : '',
            b.type !== this.paintMode ? 'crosshair-carve' : '',
          ].filter(Boolean).join(' ');

          return `
            <div class="${cls}" data-block-id="${this.esc(b.id)}" data-block-type="${b.type}" style="top:${top}px;height:${height}px" title="${this.esc(title)} (${timeRange}, ${formatDuration(dur)})">
              <div class="cal-handle cal-handle-top" data-resize="top"></div>
              <div class="cal-block-head">
                <span class="cal-block-title">${this.esc(title)}</span>
                ${compact ? `<span class="cal-block-time">${this.esc(timeRange)}</span>` : ''}
                <button type="button" class="cal-block-del" data-del-block="${this.esc(b.id)}" title="Delete block" aria-label="Delete block">&times;</button>
              </div>
              ${!compact ? `<div class="cal-block-time">${this.esc(timeRange)}</div>` : ''}
              ${!compact && b.note && height >= 56 ? `<div class="cal-block-note">${b.type === 'online' ? 'Keep Online' : 'Keep Offline'}</div>` : ''}
              <div class="cal-handle cal-handle-bottom" data-resize="bottom"></div>
            </div>`;
        }).join('');

        const nowLine = isToday
          ? `<div class="cal-now-line" style="top:${(serverMins / 60) * PX_PER_HOUR}px"></div>`
          : '';

        return `<div class="cal-day-col ${isToday ? 'is-today' : ''}" data-date="${ymd}">${recBands}${dayBlocks}${nowLine}</div>`;
      }).join('');

      if (!this.hasAutoScrolled && this.els.bodyScroll) {
        this.els.bodyScroll.scrollTop = Math.round(7.5 * PX_PER_HOUR);
        this.hasAutoScrolled = true;
      }
      this.syncHeaderScrollbarPadding();
    }

    // Single delegated listener set attached once to #view-calendar
    bindRootDelegation() {
      this.root.addEventListener('click', e => {
        const t = e.target;
        if (t.closest('#cal-empty-add')) return this.deps.openAddModal();
        if (t.closest('#cal-btn-today')) return this.goToday();
        if (t.closest('#cal-btn-prev')) return this.navigateWeek(-1);
        if (t.closest('#cal-btn-next')) return this.navigateWeek(1);
        if (t.closest('#cal-btn-undo')) return this.undo();
        if (t.closest('#cal-copy-next')) return this.copyWeekToNext();
        if (t.closest('#cal-clear-week')) return this.clearThisWeek();
        if (t.closest('#cal-export-json')) return this.exportJSON();

        if (t.closest('#cal-sync-status') && this.syncState === 'error') {
          const ws = this.currentWorkspace();
          if (ws) this.persistTeam(ws.team_id);
          return;
        }
        if (t.closest('#cal-edit-rule')) {
          const ws = this.currentWorkspace();
          if (ws) this.deps.openScheduleModal(ws.team_id);
          return;
        }
        if (t.closest('#cal-mini-prev')) {
          this.miniMonth -= 1;
          if (this.miniMonth < 0) { this.miniMonth = 11; this.miniYear -= 1; }
          return this.render();
        }
        if (t.closest('#cal-mini-next')) {
          this.miniMonth += 1;
          if (this.miniMonth > 11) { this.miniMonth = 0; this.miniYear += 1; }
          return this.render();
        }

        const modeBtn = t.closest('[data-paint-mode]');
        if (modeBtn) return this.setPaintMode(modeBtn.dataset.paintMode);

        const miniCell = t.closest('[data-mini-date]');
        if (miniCell) return this.jumpToDate(miniCell.dataset.miniDate);

        const allDayBtn = t.closest('[data-allday]');
        if (allDayBtn) return this.toggleAllDay(allDayBtn.dataset.allday);
      });

      this.root.addEventListener('change', e => {
        if (e.target && e.target.id === 'cal-ws-select') {
          this.selectedTeam = e.target.value;
          this.render();
        }
      });

      this.root.addEventListener('pointerdown', e => {
        if (!e.target.closest('#cal-time-grid')) return;
        const ws = this.currentWorkspace();
        if (ws) this.onGridPointerDown(e, ws.team_id);
      });
    }

    // Snapshot column geometry once on pointerdown to avoid reflows on pointermove
    snapshotDragGeometry(colEl) {
      const scroller = this.els?.bodyScroll;
      const scrollerRect = scroller ? scroller.getBoundingClientRect() : null;
      const cols = Array.from(this.root.querySelectorAll('.cal-day-col')).map(el => {
        const r = el.getBoundingClientRect();
        return { el, date: el.dataset.date, left: r.left, right: r.right, top: r.top };
      });
      const active = cols.find(c => c.el === colEl) || { top: colEl.getBoundingClientRect().top };
      return {
        cols,
        initialColTop: active.top,
        initialScrollTop: scroller ? scroller.scrollTop : 0,
        scrollerTop: scrollerRect ? scrollerRect.top : 0,
        scrollerBottom: scrollerRect ? scrollerRect.bottom : window.innerHeight,
      };
    }

    dragYToMinutes(d, clientY) {
      const scrollDelta = this.els?.bodyScroll ? (this.els.bodyScroll.scrollTop - d.geo.initialScrollTop) : 0;
      const y = Math.max(0, Math.min(GRID_HEIGHT, clientY - d.geo.initialColTop + scrollDelta));
      return (y / PX_PER_HOUR) * 60;
    }

    findCachedCol(d, clientX) {
      for (const c of d.geo.cols) {
        if (clientX >= c.left && clientX <= c.right) return c;
      }
      return null;
    }

    onGridPointerDown(e, teamId) {
      if (e.button !== 0) return;

      const delBtn = e.target.closest('[data-del-block]');
      if (delBtn) {
        e.stopPropagation();
        e.preventDefault();
        this.deleteBlock(delBtn.dataset.delBlock);
        return;
      }

      const col = e.target.closest('.cal-day-col');
      if (!col) return;

      const date = col.dataset.date;
      const blocks = this.getBlocks(teamId);
      const blockEl = e.target.closest('.cal-block');
      const handleEl = e.target.closest('[data-resize]');
      const geo = this.snapshotDragGeometry(col);

      if (handleEl && blockEl) {
        const blk = blocks.find(b => b.id === blockEl.dataset.blockId);
        if (!blk) return;
        e.preventDefault();
        this.startDrag({
          kind: handleEl.dataset.resize === 'top' ? 'resize-top' : 'resize-bottom',
          teamId,
          pointerId: e.pointerId,
          startX: e.clientX,
          startY: e.clientY,
          moved: true,
          block: { ...blk },
          date: blk.date,
          startMin: toMinutes(blk.start),
          endMin: toMinutes(blk.end),
          type: blk.type,
          note: blk.note || '',
          colEl: col,
          geo,
        });
        return;
      }

      if (blockEl) {
        const blk = blocks.find(b => b.id === blockEl.dataset.blockId);
        if (!blk) return;
        e.preventDefault();
        const rawMin = Math.max(0, Math.min(GRID_HEIGHT, e.clientY - geo.initialColTop)) / PX_PER_HOUR * 60;
        const anchorMin = snapMin(rawMin, 0, 1425);
        const isCarve = blk.type !== this.paintMode;
        this.startDrag({
          kind: isCarve ? 'paint-over' : 'move',
          teamId,
          pointerId: e.pointerId,
          startX: e.clientX,
          startY: e.clientY,
          moved: false,
          clickedBlock: { ...blk },
          block: { ...blk },
          date: blk.date,
          anchorMin,
          grabOffsetMin: rawMin - toMinutes(blk.start),
          durationMin: toMinutes(blk.end) - toMinutes(blk.start),
          startMin: isCarve ? anchorMin : toMinutes(blk.start),
          endMin: isCarve ? Math.min(1440, anchorMin + SNAP_MIN) : toMinutes(blk.end),
          type: isCarve ? this.paintMode : blk.type,
          note: isCarve ? '' : (blk.note || ''),
          colEl: col,
          geo,
        });
        return;
      }

      e.preventDefault();
      const rawMin = Math.max(0, Math.min(GRID_HEIGHT, e.clientY - geo.initialColTop)) / PX_PER_HOUR * 60;
      const anchorMin = snapMin(rawMin, 0, 1425);
      this.startDrag({
        kind: 'paint',
        teamId,
        pointerId: e.pointerId,
        startX: e.clientX,
        startY: e.clientY,
        moved: false,
        date,
        anchorMin,
        startMin: anchorMin,
        endMin: Math.min(1440, anchorMin + SNAP_MIN),
        type: this.paintMode,
        note: '',
        colEl: col,
        geo,
      });
    }

    startDrag(info) {
      this.drag = info;
      info.colEl.classList.add('is-dragging');
      if (info.kind === 'resize-top' || info.kind === 'resize-bottom') {
        this.renderDragPreview();
      }
    }

    renderDragPreview() {
      const d = this.drag;
      if (!d) return;
      const targetEntry = d.geo.cols.find(c => c.date === d.date);
      const targetCol = targetEntry ? targetEntry.el : d.colEl;
      if (!targetCol) return;

      const dur = Math.max(15, d.endMin - d.startMin);
      const top = (d.startMin / 60) * PX_PER_HOUR;
      const height = Math.max(18, (dur / 60) * PX_PER_HOUR);

      if (!d.previewEl) {
        const preview = document.createElement('div');
        preview.className = `cal-drag-preview ${d.type}`;
        preview.innerHTML = `<div class="cal-block-title"></div><div class="cal-block-time"></div>`;
        d.previewEl = preview;
        d.previewTitle = preview.firstChild;
        d.previewTime = preview.lastChild;
      }
      if (d.previewEl.parentNode !== targetCol) {
        targetCol.appendChild(d.previewEl);
      }
      d.previewEl.style.top = `${top}px`;
      d.previewEl.style.height = `${height}px`;
      d.previewTitle.textContent = d.note || (d.type === 'online' ? 'Keep Online' : 'Keep Offline');
      d.previewTime.textContent = `${formatShortTime(d.startMin)} – ${formatShortTime(d.endMin)} · ${formatDuration(dur)}`;
    }

    onGlobalPointerMove(e) {
      const d = this.drag;
      if (!d || e.pointerId !== d.pointerId) return;

      if (!d.moved && Math.hypot(e.clientX - d.startX, e.clientY - d.startY) < 6) return;
      d.moved = true;

      const scroller = this.els?.bodyScroll;
      if (scroller) {
        if (e.clientY < d.geo.scrollerTop + 36) scroller.scrollTop -= 16;
        else if (e.clientY > d.geo.scrollerBottom - 36) scroller.scrollTop += 16;
      }

      const rawMin = this.dragYToMinutes(d, e.clientY);
      if (d.kind === 'paint' || d.kind === 'paint-over') {
        const curMin = snapMin(rawMin, 0, 1440);
        if (curMin >= d.anchorMin) {
          d.startMin = d.anchorMin;
          d.endMin = Math.max(d.anchorMin + SNAP_MIN, Math.min(1440, curMin));
        } else {
          d.startMin = Math.max(0, curMin);
          d.endMin = Math.min(1440, Math.max(d.anchorMin, d.startMin + SNAP_MIN));
        }
      } else if (d.kind === 'resize-top') {
        d.startMin = snapMin(rawMin, 0, d.endMin - SNAP_MIN);
      } else if (d.kind === 'resize-bottom') {
        d.endMin = snapMin(rawMin, d.startMin + SNAP_MIN, 1440);
      } else if (d.kind === 'move') {
        const hover = this.findCachedCol(d, e.clientX);
        if (hover) d.date = hover.date;
        const newStart = snapMin(rawMin - d.grabOffsetMin, 0, 1440 - d.durationMin);
        d.startMin = newStart;
        d.endMin = newStart + d.durationMin;
      }

      this.renderDragPreview();
    }

    onGlobalPointerUp(e) {
      const d = this.drag;
      if (!d || e.pointerId !== d.pointerId) return;
      this.drag = null;

      d.colEl?.classList.remove('is-dragging');
      if (d.previewEl) d.previewEl.remove();

      if (!d.moved) {
        if (d.clickedBlock) {
          this.openBlockModal(d.teamId, d.clickedBlock, false);
        } else if (d.kind === 'paint') {
          const s = Math.min(1380, d.anchorMin);
          this.openBlockModal(d.teamId, {
            id: '',
            date: d.date,
            start: toHHMM(s),
            end: toHHMM(Math.min(1440, s + 60)),
            type: this.paintMode,
            note: '',
          }, true);
        }
        return;
      }

      const isEditExisting = d.kind === 'resize-top' || d.kind === 'resize-bottom' || d.kind === 'move';
      const newStart = toHHMM(d.startMin);
      const newEnd = toHHMM(d.endMin);
      if (isEditExisting && d.date === d.block.date && newStart === d.block.start && newEnd === d.block.end) {
        return;
      }

      const excludeId = isEditExisting ? d.block.id : null;
      const next = reconcileBlocks(this.getBlocks(d.teamId), {
        id: excludeId || genId(),
        date: d.date,
        start: newStart,
        end: newEnd,
        type: d.type,
        note: d.note || '',
      }, excludeId);
      this.commitBlocks(d.teamId, next);
    }

    openBlockModal(teamId, blk, isNew) {
      this.modalState = {
        teamId,
        blockId: isNew ? '' : blk.id,
        isNew,
        type: blk.type || 'online',
      };
      document.getElementById('cal-modal-title').textContent = isNew ? 'Add Calendar Block' : 'Edit Calendar Block';
      document.getElementById('cal-block-date').value = blk.date;

      const startSel = document.getElementById('cal-block-start');
      const endSel = document.getElementById('cal-block-end');
      startSel.innerHTML = buildTimeOptions(false, blk.start);
      endSel.innerHTML = buildTimeOptions(true, blk.end);
      startSel.value = blk.start;
      endSel.value = blk.end;

      document.getElementById('cal-block-note').value = blk.note || '';
      document.getElementById('cal-block-error').classList.add('hidden');
      document.getElementById('cal-block-delete').classList.toggle('hidden', isNew);
      this.renderModalTypeToggle();
      this.modal.classList.remove('hidden');
      document.getElementById('cal-block-note').focus();
    }

    renderModalTypeToggle() {
      const t = this.modalState?.type || 'online';
      document.getElementById('cal-type-online').classList.toggle('active-online', t === 'online');
      document.getElementById('cal-type-offline').classList.toggle('active-offline', t === 'offline');
    }

    bindModal() {
      document.getElementById('cal-type-online')?.addEventListener('click', () => {
        if (!this.modalState) return;
        this.modalState.type = 'online';
        this.renderModalTypeToggle();
      });
      document.getElementById('cal-type-offline')?.addEventListener('click', () => {
        if (!this.modalState) return;
        this.modalState.type = 'offline';
        this.renderModalTypeToggle();
      });
      document.getElementById('cal-block-allday')?.addEventListener('click', () => {
        document.getElementById('cal-block-start').value = '00:00';
        document.getElementById('cal-block-end').value = '24:00';
      });
      document.getElementById('cal-block-delete')?.addEventListener('click', () => {
        if (!this.modalState || this.modalState.isNew) return;
        const { teamId, blockId } = this.modalState;
        this.modal.classList.add('hidden');
        this.commitBlocks(teamId, this.getBlocks(teamId).filter(b => b.id !== blockId), { toast: 'Block deleted' });
      });
      document.getElementById('form-cal-block')?.addEventListener('submit', e => {
        e.preventDefault();
        if (!this.modalState) return;
        const errEl = document.getElementById('cal-block-error');
        errEl.classList.add('hidden');

        const date = document.getElementById('cal-block-date').value;
        const start = document.getElementById('cal-block-start').value;
        const end = document.getElementById('cal-block-end').value;
        const note = document.getElementById('cal-block-note').value.trim();

        if (!date || !/^\d{4}-\d{2}-\d{2}$/.test(date)) {
          errEl.textContent = 'Pick a valid date.';
          errEl.classList.remove('hidden');
          return;
        }
        if (toMinutes(start) >= toMinutes(end)) {
          errEl.textContent = 'End time must be after start time.';
          errEl.classList.remove('hidden');
          return;
        }

        const { teamId, blockId, isNew, type } = this.modalState;
        const next = reconcileBlocks(
          this.getBlocks(teamId),
          { id: isNew ? genId() : blockId, date, start, end, type, note },
          isNew ? null : blockId
        );
        this.modal.classList.add('hidden');
        this.jumpToDate(date);
        this.commitBlocks(teamId, next, { toast: isNew ? 'Calendar block added' : 'Calendar block updated' });
      });
    }

    bindGlobalEvents() {
      window.addEventListener('pointermove', e => this.onGlobalPointerMove(e));
      window.addEventListener('pointerup', e => this.onGlobalPointerUp(e));
      window.addEventListener('pointercancel', e => this.onGlobalPointerUp(e));
      window.addEventListener('resize', () => {
        if (this.isActive()) this.syncHeaderScrollbarPadding();
      });

      document.addEventListener('keydown', e => {
        if (!this.isActive()) return;
        const tag = (document.activeElement?.tagName || '').toLowerCase();
        if (tag === 'input' || tag === 'textarea' || tag === 'select') return;
        const anyModalOpen = Array.from(document.querySelectorAll('.backdrop')).some(el => !el.classList.contains('hidden'));
        if (anyModalOpen) return;

        if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'z') {
          e.preventDefault();
          this.undo();
        } else if (e.key === '1') {
          this.setPaintMode('online');
        } else if (e.key === '2') {
          this.setPaintMode('offline');
        } else if (e.key === 't' || e.key === 'T') {
          this.goToday();
        } else if (e.key === 'ArrowLeft') {
          this.navigateWeek(-1);
        } else if (e.key === 'ArrowRight') {
          this.navigateWeek(1);
        }
      });
    }
  }

  window.SlackarrCalendar = SlackarrCalendar;
})();
