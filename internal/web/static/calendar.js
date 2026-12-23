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

  // Civil-date helpers (noon local time avoids all UTC/DST off-by-one bugs)
  function parseYMD(str) {
    const parts = String(str || '').split('-').map(Number);
    if (parts.length !== 3 || parts.some(isNaN)) {
      const now = new Date();
      return new Date(now.getFullYear(), now.getMonth(), now.getDate(), 12, 0, 0, 0);
    }
    return new Date(parts[0], parts[1] - 1, parts[2], 12, 0, 0, 0);
  }

  function formatYMD(d) {
    const y = d.getFullYear();
    const m = String(d.getMonth() + 1).padStart(2, '0');
    const day = String(d.getDate()).padStart(2, '0');
    return `${y}-${m}-${day}`;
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
    if (isNaN(h) || isNaN(m)) return 0;
    return Math.max(0, Math.min(1440, h * 60 + m));
  }

  function toHHMM(mins) {
    const clamped = Math.max(0, Math.min(1440, Math.round(mins)));
    if (clamped === 1440) return '24:00';
    const h = Math.floor(clamped / 60);
    const m = clamped % 60;
    return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`;
  }

  function format12h(mins) {
    if (mins === 1440 || mins === 0) return '12:00 AM';
    const h = Math.floor(mins / 60);
    const m = mins % 60;
    const suffix = h >= 12 ? 'PM' : 'AM';
    const h12 = h % 12 === 0 ? 12 : h % 12;
    return `${h12}:${String(m).padStart(2, '0')} ${suffix}`;
  }

  function formatShortTime(mins) {
    if (mins === 1440 || mins === 0) return '12 AM';
    const h = Math.floor(mins / 60);
    const m = mins % 60;
    const suffix = h >= 12 ? 'PM' : 'AM';
    const h12 = h % 12 === 0 ? 12 : h % 12;
    return m === 0 ? `${h12} ${suffix}` : `${h12}:${String(m).padStart(2, '0')} ${suffix}`;
  }

  function formatDuration(mins) {
    const h = Math.floor(mins / 60);
    const m = mins % 60;
    if (h === 0) return `${m}m`;
    if (m === 0) return `${h}h`;
    return `${h}h ${m}m`;
  }

  function snapMin(mins, minVal = 0, maxVal = 1440) {
    const snapped = Math.round(mins / SNAP_MIN) * SNAP_MIN;
    return Math.max(minVal, Math.min(maxVal, snapped));
  }

  function genId() {
    if (window.crypto && typeof window.crypto.randomUUID === 'function') {
      return 'blk-' + window.crypto.randomUUID().slice(0, 12);
    }
    return 'blk-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 8);
  }

  function escapeHTML(str) {
    return String(str ?? '').replace(/[&<>"']/g, ch => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
    }[ch]));
  }

  // Reconcile a new or edited block against existing blocks on the same date:
  // - Opposite-type overlapping blocks are trimmed or split cleanly around target
  // - Same-type overlapping (or contiguous identical-note) blocks merge cleanly
  function reconcileBlocks(existingBlocks, target, excludeId = null) {
    const otherDays = [];
    const sameDay = [];
    for (const b of existingBlocks) {
      if (excludeId && b.id === excludeId) continue;
      if (b.date !== target.date) {
        otherDays.push({ ...b });
      } else {
        sameDay.push({
          ...b,
          _s: toMinutes(b.start),
          _e: toMinutes(b.end),
        });
      }
    }

    let tStart = toMinutes(target.start);
    let tEnd = toMinutes(target.end);
    let tNote = (target.note || '').trim();
    const tType = target.type;
    const tId = target.id || genId();

    const kept = [];
    for (const b of sameDay) {
      if (b.type !== tType) {
        if (b._e <= tStart || b._s >= tEnd) {
          kept.push(b);
        } else {
          // Carve / split opposite-type block
          if (b._s < tStart) {
            kept.push({ ...b, id: genId(), start: toHHMM(b._s), end: toHHMM(tStart), _s: b._s, _e: tStart });
          }
          if (b._e > tEnd) {
            kept.push({ ...b, id: genId(), start: toHHMM(tEnd), end: toHHMM(b._e), _s: tEnd, _e: b._e });
          }
        }
      } else {
        const overlaps = b._s < tEnd && b._e > tStart;
        const touchesSameNote = (b._e === tStart || b._s === tEnd) && ((b.note || '').trim() === tNote);
        if (overlaps || touchesSameNote) {
          tStart = Math.min(tStart, b._s);
          tEnd = Math.max(tEnd, b._e);
          if (!tNote && b.note) tNote = b.note.trim();
        } else {
          kept.push(b);
        }
      }
    }

    // Re-check kept same-type blocks in case merging widened [tStart, tEnd] into another same-type block
    const finalSameDay = [];
    for (const b of kept) {
      if (b.type === tType) {
        const overlaps = b._s < tEnd && b._e > tStart;
        const touchesSameNote = (b._e === tStart || b._s === tEnd) && ((b.note || '').trim() === tNote);
        if (overlaps || touchesSameNote) {
          tStart = Math.min(tStart, b._s);
          tEnd = Math.max(tEnd, b._e);
          if (!tNote && b.note) tNote = b.note.trim();
          continue;
        }
      }
      finalSameDay.push({
        id: b.id,
        date: b.date,
        start: toHHMM(b._s),
        end: toHHMM(b._e),
        type: b.type,
        note: (b.note || '').trim(),
      });
    }

    finalSameDay.push({
      id: tId,
      date: target.date,
      start: toHHMM(tStart),
      end: toHHMM(tEnd),
      type: tType,
      note: tNote,
    });

    const combined = otherDays.concat(finalSameDay);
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
    const d = parseYMD(ymd);
    const todayName = DOW_NAMES[d.getDay()];
    const prevDate = parseYMD(addDays(ymd, -1));
    const prevName = DOW_NAMES[prevDate.getDay()];
    const allowDay = name => activeSet.size === 0 || activeSet.has(name);

    const bands = [];
    if (eMin < sMin) {
      // Overnight recurring window
      if (allowDay(prevName) && eMin > 0) {
        bands.push({ start: 0, end: eMin, label: 'Recurring' });
      }
      if (allowDay(todayName) && sMin < 1440) {
        bands.push({ start: sMin, end: 1440, label: 'Recurring' });
      }
    } else if (allowDay(todayName) && eMin > sMin) {
      bands.push({ start: sMin, end: eMin, label: 'Recurring' });
    }
    return bands;
  }

  // Build <option> HTML for 15-min time selectors
  function buildTimeOptions(allowEndOfDay, includeValue) {
    const vals = [];
    const max = allowEndOfDay ? 1440 : 1425;
    const min = allowEndOfDay ? 15 : 0;
    for (let m = min; m <= max; m += 15) {
      vals.push(m);
    }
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

  class SlackarrCalendar {
    constructor(deps) {
      this.deps = deps; // { api, getState, refreshState, showToast, openScheduleModal, openAddModal }
      this.selectedTeam = null;
      this.paintMode = 'online'; // 'online' | 'offline'
      this.todayYMD = formatYMD(new Date());
      this.weekStart = startOfWeekSun(this.todayYMD);
      this.miniYear = parseYMD(this.todayYMD).getFullYear();
      this.miniMonth = parseYMD(this.todayYMD).getMonth();

      this.localBlocksByTeam = new Map();
      this.undoStacks = new Map(); // teamId -> Array<blocks[]>
      this.savingTeams = new Set();
      this.pendingSaveTeams = new Set();
      this.syncState = 'saved'; // 'saved' | 'saving' | 'error'
      this.hasAutoScrolled = false;
      this.drag = null;
      this.modalState = null;

      this.root = document.getElementById('view-calendar');
      this.modal = document.getElementById('modal-cal-block');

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
      if (!this.hasAutoScrolled) {
        const scroller = document.getElementById('cal-body-scroll');
        if (scroller) {
          scroller.scrollTop = Math.round(7.5 * PX_PER_HOUR); // 7:30 AM
          this.hasAutoScrolled = true;
        }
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

      // Sync server calendar blocks into local cache unless actively dragging/saving that workspace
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
      const st = this.deps.getState();
      const list = st?.workspaces || [];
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
      const prev = this.getBlocks(teamId);
      if (recordUndo) {
        this.pushUndo(teamId, prev);
      }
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
            id: b.id,
            date: b.date,
            start: b.start,
            end: b.end,
            type: b.type,
            note: b.note || '',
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
        if (!this.drag) {
          this.render();
        }
        if (this.syncState === 'saved') {
          this.deps.refreshState(false).catch(() => {});
        }
      }
    }

    updateSyncBadge() {
      const el = document.getElementById('cal-sync-status');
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

    undo() {
      const ws = this.currentWorkspace();
      if (!ws) return;
      const stack = this.undoStacks.get(ws.team_id);
      if (!stack || stack.length === 0) return;
      const prev = stack.pop();
      this.commitBlocks(ws.team_id, prev, { recordUndo: false, toast: 'Undid last calendar change' });
    }

    navigateWeek(deltaWeeks) {
      this.weekStart = addDays(this.weekStart, deltaWeeks * 7);
      const mid = parseYMD(addDays(this.weekStart, 3));
      this.miniYear = mid.getFullYear();
      this.miniMonth = mid.getMonth();
      this.render();
    }

    goToday() {
      this.weekStart = startOfWeekSun(this.todayYMD);
      const d = parseYMD(this.todayYMD);
      this.miniYear = d.getFullYear();
      this.miniMonth = d.getMonth();
      this.render();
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
      const remaining = current.filter(b => !weekDates.has(b.date));
      this.commitBlocks(ws.team_id, remaining, {
        toast: `Cleared ${inWeek.length} block${inWeek.length === 1 ? '' : 's'} from this week (Undo available)`
      });
    }

    exportJSON() {
      const ws = this.currentWorkspace();
      if (!ws) return;
      const blocks = this.getBlocks(ws.team_id);
      const payload = {
        workspace: ws.name,
        team_id: ws.team_id,
        timezone: this.deps.getState()?.timezone || 'UTC',
        exported_at: new Date().toISOString(),
        blocks,
      };
      const json = JSON.stringify(payload, null, 2);
      const blob = new Blob([json], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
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
        const next = blocks.filter(b => b.id !== existingFull.id);
        this.commitBlocks(ws.team_id, next, { toast: `Removed all-day block on ${ymd}` });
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
      const scroller = document.getElementById('cal-body-scroll');
      const headers = document.getElementById('cal-day-headers');
      if (!scroller || !headers) return;
      const sbw = Math.max(0, scroller.offsetWidth - scroller.clientWidth);
      headers.style.paddingRight = `${sbw}px`;
    }

    render() {
      const st = this.deps.getState();
      const list = st?.workspaces || [];

      if (list.length === 0) {
        this.root.innerHTML = `
          <div class="card empty-state">
            <h3>Add a workspace to use the Calendar</h3>
            <p>Once you connect a Slack workspace, you can navigate weeks and click &amp; drag Keep Online and Keep Offline blocks right on the calendar.</p>
            <button type="button" class="btn btn-primary" id="cal-empty-add">+ Add Workspace</button>
          </div>`;
        const addBtn = document.getElementById('cal-empty-add');
        if (addBtn) addBtn.addEventListener('click', () => this.deps.openAddModal());
        return;
      }

      const ws = this.currentWorkspace();
      const blocks = this.getBlocks(ws.team_id);
      const prevScroll = document.getElementById('cal-body-scroll')?.scrollTop;
      const undoCount = (this.undoStacks.get(ws.team_id) || []).length;

      const weekDates = Array.from({ length: 7 }, (_, i) => addDays(this.weekStart, i));
      const weekDateSet = new Set(weekDates);

      // Index blocks by date
      const blocksByDate = new Map();
      for (const b of blocks) {
        if (!blocksByDate.has(b.date)) blocksByDate.set(b.date, []);
        blocksByDate.get(b.date).push(b);
      }

      // Build Mini-Month cells (42 cells = 6 weeks starting Sunday)
      const firstOfMonth = new Date(this.miniYear, this.miniMonth, 1, 12, 0, 0, 0);
      const gridStart = addDays(formatYMD(firstOfMonth), -firstOfMonth.getDay());
      const miniCellsHTML = Array.from({ length: 42 }, (_, idx) => {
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

      // Build Day Headers + All-Day toggles
      const dayHeadersHTML = weekDates.map((ymd, idx) => {
        const d = parseYMD(ymd);
        const isToday = ymd === this.todayYMD;
        const dayBlocks = blocksByDate.get(ymd) || [];
        const fullBlock = dayBlocks.find(b => b.start === '00:00' && b.end === '24:00');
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
            <button type="button" class="${allDayCls}" data-allday="${ymd}" title="Toggle all-day ${this.paintMode === 'online' ? 'Keep Online' : 'Keep Offline'}">${escapeHTML(allDayText)}</button>
          </div>`;
      }).join('');

      // Time Gutter Labels (1 AM .. 11 PM)
      const gutterHTML = Array.from({ length: 23 }, (_, i) => {
        const hour = i + 1;
        const top = hour * PX_PER_HOUR;
        const label = hour < 12 ? `${hour} AM` : hour === 12 ? '12 PM' : `${hour - 12} PM`;
        return `<span class="cal-hour-label" style="top:${top}px">${label}</span>`;
      }).join('');

      // Day Columns (recurring ghost bands + calendar blocks + now line)
      const serverMins = typeof st?.server_minutes === 'number'
        ? st.server_minutes
        : (new Date().getHours() * 60 + new Date().getMinutes());

      const dayColsHTML = weekDates.map(ymd => {
        const isToday = ymd === this.todayYMD;
        const recBands = recurringBandsForDate(ws.schedule, ymd).map(band => {
          const top = (band.start / 60) * PX_PER_HOUR;
          const height = Math.max(12, ((band.end - band.start) / 60) * PX_PER_HOUR);
          return `<div class="cal-recurring-band" style="top:${top}px;height:${height}px">${height >= 26 ? `<span class="cal-recurring-tag">${escapeHTML(band.label)}</span>` : ''}</div>`;
        }).join('');

        const dayBlocks = (blocksByDate.get(ymd) || []).map(b => {
          const sMin = toMinutes(b.start);
          const eMin = toMinutes(b.end);
          const dur = Math.max(15, eMin - sMin);
          const top = (sMin / 60) * PX_PER_HOUR;
          const height = Math.max(18, (dur / 60) * PX_PER_HOUR);
          const compact = dur <= 30;
          const isOpposite = b.type !== this.paintMode;
          const title = b.note ? b.note : (b.type === 'online' ? 'Keep Online' : 'Keep Offline');
          const timeRange = `${formatShortTime(sMin)} – ${formatShortTime(eMin)}`;
          const cls = [
            'cal-block',
            b.type,
            compact ? 'compact' : '',
            isOpposite ? 'crosshair-carve' : '',
          ].filter(Boolean).join(' ');

          return `
            <div class="${cls}" data-block-id="${escapeHTML(b.id)}" data-block-type="${b.type}" style="top:${top}px;height:${height}px" title="${escapeHTML(title)} (${timeRange}, ${formatDuration(dur)})">
              <div class="cal-handle cal-handle-top" data-resize="top"></div>
              <div class="cal-block-head">
                <span class="cal-block-title">${escapeHTML(title)}</span>
                ${compact ? `<span class="cal-block-time">${escapeHTML(timeRange)}</span>` : ''}
                <button type="button" class="cal-block-del" data-del-block="${escapeHTML(b.id)}" title="Delete block" aria-label="Delete block">&times;</button>
              </div>
              ${!compact ? `<div class="cal-block-time">${escapeHTML(timeRange)}</div>` : ''}
              ${!compact && b.note && height >= 56 ? `<div class="cal-block-note">${b.type === 'online' ? 'Keep Online' : 'Keep Offline'}</div>` : ''}
              <div class="cal-handle cal-handle-bottom" data-resize="bottom"></div>
            </div>`;
        }).join('');

        const nowLine = isToday
          ? `<div class="cal-now-line" style="top:${(serverMins / 60) * PX_PER_HOUR}px"></div>`
          : '';

        return `<div class="cal-day-col ${isToday ? 'is-today' : ''}" data-date="${ymd}">${recBands}${dayBlocks}${nowLine}</div>`;
      }).join('');

      const wsOptionsHTML = list.map(w =>
        `<option value="${escapeHTML(w.team_id)}" ${w.team_id === ws.team_id ? 'selected' : ''}>${escapeHTML(w.name)}</option>`
      ).join('');

      const tz = st?.timezone || 'UTC';
      const weekCount = weekDates.reduce((acc, ymd) => acc + (blocksByDate.get(ymd)?.length || 0), 0);

      this.root.innerHTML = `
        <div class="cal-root">
          <div class="cal-toolbar">
            <div class="cal-toolbar-group">
              <button type="button" class="btn btn-sm" id="cal-btn-today">Today</button>
              <div class="cal-nav-arrows">
                <button type="button" id="cal-btn-prev" aria-label="Previous week" title="Previous week">&lsaquo;</button>
                <button type="button" id="cal-btn-next" aria-label="Next week" title="Next week">&rsaquo;</button>
              </div>
              <h2 class="cal-range-title tabular" id="cal-range-title">${escapeHTML(formatWeekRange(this.weekStart))}</h2>
            </div>

            <div class="cal-mode-switch" role="group" aria-label="Calendar paint mode">
              <button type="button" class="cal-mode-btn ${this.paintMode === 'online' ? 'active-online' : ''}" data-paint-mode="online" title="Shortcut: 1">
                <span class="cal-swatch cal-swatch-online"></span>
                Keep Online
              </button>
              <button type="button" class="cal-mode-btn ${this.paintMode === 'offline' ? 'active-offline' : ''}" data-paint-mode="offline" title="Shortcut: 2">
                <span class="cal-swatch cal-swatch-offline"></span>
                Keep Offline
              </button>
            </div>

            <div class="cal-toolbar-group">
              ${list.length > 1 ? `<select id="cal-ws-select" class="cal-ws-select" aria-label="Workspace">${wsOptionsHTML}</select>` : `<span class="badge badge-muted">${escapeHTML(ws.name)}</span>`}
              <button type="button" class="btn btn-sm" id="cal-btn-undo" ${undoCount === 0 ? 'disabled' : ''} title="Undo (Ctrl+Z)">Undo</button>
              <span id="cal-sync-status" class="cal-sync-pill">${this.syncState === 'saving' ? 'Saving...' : this.syncState === 'error' ? 'Save failed · Retry' : 'Synced'}</span>
            </div>
          </div>

          <div class="cal-workspace">
            <aside class="cal-sidebar">
              <div class="cal-side-card cal-mini">
                <div class="cal-mini-head">
                  <span class="cal-mini-title">${MONTH_NAMES[this.miniMonth]} ${this.miniYear}</span>
                  <div class="cal-mini-nav">
                    <button type="button" id="cal-mini-prev" aria-label="Previous month">&lsaquo;</button>
                    <button type="button" id="cal-mini-next" aria-label="Next month">&rsaquo;</button>
                  </div>
                </div>
                <div class="cal-mini-weekdays">
                  <span>S</span><span>M</span><span>T</span><span>W</span><span>T</span><span>F</span><span>S</span>
                </div>
                <div class="cal-mini-grid" id="cal-mini-grid">${miniCellsHTML}</div>
              </div>

              <div class="cal-side-card">
                <div class="cal-rule-row">
                  <div style="min-width:0;">
                    <div class="cal-rule-label">Base Recurring Rule</div>
                    <div class="cal-rule-value">${escapeHTML(ws.schedule_label)}</div>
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
                  <button type="button" class="btn btn-sm btn-ghost-danger" id="cal-clear-week" ${weekCount === 0 ? 'disabled' : ''}>Clear This Week (${weekCount})</button>
                  <button type="button" class="btn btn-sm" id="cal-export-json">Export Schedule JSON</button>
                </div>
                <div class="cal-tz-footer tabular">
                  <span>Timezone</span>
                  <strong>${escapeHTML(tz)}</strong>
                </div>
              </div>
            </aside>

            <div class="cal-main">
              <div class="cal-scroll-x">
                <div class="cal-grid-frame">
                  <div class="cal-day-headers" id="cal-day-headers">
                    <div class="cal-gutter-head">All day</div>
                    ${dayHeadersHTML}
                  </div>
                  <div class="cal-body-scroll" id="cal-body-scroll">
                    <div class="cal-time-grid" id="cal-time-grid">
                      <div class="cal-time-gutter">${gutterHTML}</div>
                      ${dayColsHTML}
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>`;

      const scroller = document.getElementById('cal-body-scroll');
      if (scroller) {
        if (typeof prevScroll === 'number') {
          scroller.scrollTop = prevScroll;
        } else if (!this.hasAutoScrolled) {
          scroller.scrollTop = Math.round(7.5 * PX_PER_HOUR);
          this.hasAutoScrolled = true;
        }
      }

      this.updateSyncBadge();
      this.syncHeaderScrollbarPadding();
      this.bindRenderedControls(ws.team_id);
    }

    bindRenderedControls(teamId) {
      document.getElementById('cal-btn-today')?.addEventListener('click', () => this.goToday());
      document.getElementById('cal-btn-prev')?.addEventListener('click', () => this.navigateWeek(-1));
      document.getElementById('cal-btn-next')?.addEventListener('click', () => this.navigateWeek(1));
      document.getElementById('cal-btn-undo')?.addEventListener('click', () => this.undo());

      document.getElementById('cal-sync-status')?.addEventListener('click', () => {
        if (this.syncState === 'error') this.persistTeam(teamId);
      });

      this.root.querySelectorAll('[data-paint-mode]').forEach(btn => {
        btn.addEventListener('click', () => {
          this.paintMode = btn.dataset.paintMode;
          this.render();
        });
      });

      document.getElementById('cal-ws-select')?.addEventListener('change', e => {
        this.selectedTeam = e.target.value;
        this.render();
      });

      document.getElementById('cal-mini-prev')?.addEventListener('click', () => {
        this.miniMonth -= 1;
        if (this.miniMonth < 0) {
          this.miniMonth = 11;
          this.miniYear -= 1;
        }
        this.render();
      });

      document.getElementById('cal-mini-next')?.addEventListener('click', () => {
        this.miniMonth += 1;
        if (this.miniMonth > 11) {
          this.miniMonth = 0;
          this.miniYear += 1;
        }
        this.render();
      });

      document.getElementById('cal-mini-grid')?.addEventListener('click', e => {
        const cell = e.target.closest('[data-mini-date]');
        if (!cell) return;
        this.jumpToDate(cell.dataset.miniDate);
      });

      document.getElementById('cal-edit-rule')?.addEventListener('click', () => {
        this.deps.openScheduleModal(teamId);
      });

      document.getElementById('cal-copy-next')?.addEventListener('click', () => this.copyWeekToNext());
      document.getElementById('cal-clear-week')?.addEventListener('click', () => this.clearThisWeek());
      document.getElementById('cal-export-json')?.addEventListener('click', () => this.exportJSON());

      document.getElementById('cal-day-headers')?.addEventListener('click', e => {
        const btn = e.target.closest('[data-allday]');
        if (!btn) return;
        this.toggleAllDay(btn.dataset.allday);
      });

      // Pointer interactions on the 7-day grid
      const grid = document.getElementById('cal-time-grid');
      if (grid) {
        grid.addEventListener('pointerdown', e => this.onGridPointerDown(e, teamId));
      }
    }

    yToMinutes(colEl, clientY) {
      const rect = colEl.getBoundingClientRect();
      const y = Math.max(0, Math.min(GRID_HEIGHT, clientY - rect.top));
      return (y / PX_PER_HOUR) * 60;
    }

    findColUnderPointer(clientX) {
      const cols = this.root.querySelectorAll('.cal-day-col');
      for (const col of cols) {
        const rect = col.getBoundingClientRect();
        if (clientX >= rect.left && clientX <= rect.right) {
          return col;
        }
      }
      return null;
    }

    onGridPointerDown(e, teamId) {
      if (e.button !== 0) return;

      // Quick delete button click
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
        });
        return;
      }

      if (blockEl) {
        const blk = blocks.find(b => b.id === blockEl.dataset.blockId);
        if (!blk) return;
        e.preventDefault();
        const rawMin = this.yToMinutes(col, e.clientY);
        const anchorMin = snapMin(rawMin, 0, 1425);
        // If user has opposite paint tool active, dragging paints/carves a new block!
        // Clicking without dragging still opens Edit Block modal for the clicked block.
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
          endMin: isCarve ? Math.min(1440, anchorMin + 15) : toMinutes(blk.end),
          type: isCarve ? this.paintMode : blk.type,
          note: isCarve ? '' : (blk.note || ''),
          colEl: col,
        });
        return;
      }

      // Empty slot: paint new block on drag, or open create modal on simple click
      e.preventDefault();
      const rawMin = this.yToMinutes(col, e.clientY);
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
      if (d.previewEl) d.previewEl.remove();

      const targetCol = this.root.querySelector(`.cal-day-col[data-date="${d.date}"]`) || d.colEl;
      if (!targetCol) return;

      const dur = Math.max(15, d.endMin - d.startMin);
      const top = (d.startMin / 60) * PX_PER_HOUR;
      const height = Math.max(18, (dur / 60) * PX_PER_HOUR);

      const preview = document.createElement('div');
      preview.className = `cal-drag-preview ${d.type}`;
      preview.style.top = `${top}px`;
      preview.style.height = `${height}px`;
      const label = d.note || (d.type === 'online' ? 'Keep Online' : 'Keep Offline');
      preview.innerHTML = `
        <div class="cal-block-title">${escapeHTML(label)}</div>
        <div class="cal-block-time">${formatShortTime(d.startMin)} – ${formatShortTime(d.endMin)} · ${formatDuration(dur)}</div>`;
      targetCol.appendChild(preview);
      d.previewEl = preview;
    }

    onGlobalPointerMove(e) {
      const d = this.drag;
      if (!d || e.pointerId !== d.pointerId) return;

      const dist = Math.hypot(e.clientX - d.startX, e.clientY - d.startY);
      if (!d.moved && dist < 6) return;
      d.moved = true;

      // Auto-scroll when near vertical edges of scrollable grid
      const scroller = document.getElementById('cal-body-scroll');
      if (scroller) {
        const sRect = scroller.getBoundingClientRect();
        if (e.clientY < sRect.top + 36) scroller.scrollTop -= 16;
        else if (e.clientY > sRect.bottom - 36) scroller.scrollTop += 16;
      }

      if (d.kind === 'paint' || d.kind === 'paint-over') {
        const curMin = snapMin(this.yToMinutes(d.colEl, e.clientY), 0, 1440);
        if (curMin >= d.anchorMin) {
          d.startMin = d.anchorMin;
          d.endMin = Math.max(d.anchorMin + SNAP_MIN, Math.min(1440, curMin));
        } else {
          d.startMin = Math.max(0, curMin);
          d.endMin = Math.min(1440, Math.max(d.anchorMin, d.startMin + SNAP_MIN));
        }
      } else if (d.kind === 'resize-top') {
        const curMin = snapMin(this.yToMinutes(d.colEl, e.clientY), 0, d.endMin - SNAP_MIN);
        d.startMin = curMin;
      } else if (d.kind === 'resize-bottom') {
        const curMin = snapMin(this.yToMinutes(d.colEl, e.clientY), d.startMin + SNAP_MIN, 1440);
        d.endMin = curMin;
      } else if (d.kind === 'move') {
        const hoverCol = this.findColUnderPointer(e.clientX) || d.colEl;
        d.date = hoverCol.dataset.date;
        const rawTop = this.yToMinutes(hoverCol, e.clientY) - d.grabOffsetMin;
        const newStart = snapMin(rawTop, 0, 1440 - d.durationMin);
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
          const end = Math.min(1440, s + 60);
          this.openBlockModal(d.teamId, {
            id: '',
            date: d.date,
            start: toHHMM(s),
            end: toHHMM(end),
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

      const current = this.getBlocks(d.teamId);
      const excludeId = isEditExisting ? d.block.id : null;
      const target = {
        id: excludeId || genId(),
        date: d.date,
        start: newStart,
        end: newEnd,
        type: d.type,
        note: d.note || '',
      };
      const next = reconcileBlocks(current, target, excludeId);
      this.commitBlocks(d.teamId, next);
    }

    // Edit / Create Block Modal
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
      const onBtn = document.getElementById('cal-type-online');
      const offBtn = document.getElementById('cal-type-offline');
      onBtn.classList.toggle('active-online', t === 'online');
      offBtn.classList.toggle('active-offline', t === 'offline');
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
        const next = this.getBlocks(teamId).filter(b => b.id !== blockId);
        this.commitBlocks(teamId, next, { toast: 'Block deleted' });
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
          this.paintMode = 'online';
          this.render();
        } else if (e.key === '2') {
          this.paintMode = 'offline';
          this.render();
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
