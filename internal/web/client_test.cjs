const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function runScript(name, globals) {
  return vm.runInNewContext(fs.readFileSync(path.join(__dirname, "static", name), "utf8"), {
    URLSearchParams,
    ...globals
  }, { filename: name });
}

function memoryStorage() {
  const values = new Map();
  return {
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, value) => values.set(key, value),
    removeItem: (key) => values.delete(key)
  };
}

const tick = () => new Promise(setImmediate);

test("свежий запуск проверяется в живой сессии, навигация не отправляет его повторно", async () => {
  const sessionStorage = memoryStorage();
  const sent = [];
  let reloads = 0;
  let reveals = 0;
  async function open(hash, changed) {
    const window = {
      addEventListener() {},
      Telegram: { WebApp: { initData: "hash=" + hash, ready() {}, expand() {} } }
    };
    const status = {};
    runScript("auth.js", {
      window,
      sessionStorage,
      document: {
        getElementById: (id) => id === "tg-status" ? status : null,
        documentElement: { classList: { remove() { reveals++; } } }
      },
      location: { reload() { reloads++; } },
      fetch: async (url, options) => {
        sent.push([url, options.body.get("init_data")]);
        return { ok: true, json: async () => ({ changed }) };
      }
    });
    return window.lifelogReady;
  }
  assert.equal(await open("abc", false), true);
  assert.equal(await open("ABC", false), true);
  assert.equal(await open("def", true), false);
  assert.equal(await open("def", false), true);
  assert.deepEqual(sent, [["/auth/telegram", "hash=abc"], ["/auth/telegram", "hash=def"]]);
  assert.equal(reloads, 1);
  assert.equal(reveals, 3);
});

test("при повторе шага нового PIN сохраняется текущий PIN", async () => {
  let press;
  const submitted = [];
  const timers = [];
  const dots = { classList: { add() {}, remove() {} } };
  const root = {
    dataset: { mode: "change", length: "6" },
    querySelectorAll: () => [],
    querySelector: () => dots
  };
  runScript("pin.js", {
    window: {},
    document: {
      querySelector: () => root,
      getElementById: () => ({}),
      addEventListener: (event, handler) => { press = handler; }
    },
    setTimeout: (fn) => timers.push(fn),
    fetch: async (url, { body }) => {
      submitted.push(Object.fromEntries(body));
      return { ok: false, status: 400, json: async () => ({ error: "Проверь новый PIN", step: "new" }) };
    }
  });
  await tick();
  function enter(digits) {
    for (const key of digits) press({ key });
    timers.shift()();
  }
  enter("123456");
  enter("123456");
  enter("123456");
  await tick();
  enter("654321");
  enter("654321");
  assert.deepEqual(submitted, [
    { old: "123456", pin: "123456", pin2: "123456" },
    { old: "123456", pin: "654321", pin2: "654321" }
  ]);
});

test("черновик переживает уход без подтверждения и восстанавливается только для своего пользователя", async () => {
  const sessionStorage = memoryStorage();
  const sent = [];
  function open(userId, locked) {
    let input;
    let pagehide;
    const report = {
      name: "report", value: "", closest: () => null,
      addEventListener: (event, fn) => { input = fn; }
    };
    const form = {
      dataset: { id: "7", userId },
      elements: [report],
      addEventListener() {},
      querySelector: () => null,
      querySelectorAll: (selector) => selector.startsWith("textarea") ? [report] : []
    };
    runScript("app.js", {
      window: { addEventListener: (event, fn) => { pagehide = fn; } },
      document: {
        hidden: locked,
        querySelectorAll: (selector) => selector === "form.day" ? [form] : [],
        querySelector: () => null,
        addEventListener() {}
      },
      sessionStorage, setTimeout: () => 1, clearTimeout() {},
      fetch: async (url, { keepalive, body }) => {
        sent.push([url, keepalive, body.get("value")]);
        return locked
          ? { ok: false, status: 401, json: async () => ({ locked: true }) }
          : { ok: true, json: async () => ({ value: body.get("value") }) };
      }
    });
    return { report, type(value) { report.value = value; input(); }, hide() { pagehide(); } };
  }
  const key = "lifelog-draft-1-7-report";
  const first = open("1", true);
  await tick();
  first.type("Черновик");
  assert.notEqual(sessionStorage.getItem(key), null);
  first.hide();
  await tick();
  assert.deepEqual(sent, [["/days/7/field", true, "Черновик"]]);
  assert.notEqual(sessionStorage.getItem(key), null);

  const other = open("2", false);
  await tick();
  assert.equal(other.report.value, "");
  assert.equal(sent.length, 1);

  const restored = open("1", false);
  await tick();
  assert.equal(restored.report.value, "Черновик");
  assert.deepEqual(sent[1], ["/days/7/field", false, "Черновик"]);
  assert.equal(sessionStorage.getItem(key), null);
});

test("кнопки энергии сохраняют значение и снимают выбор при повторном нажатии", async () => {
  const sessionStorage = memoryStorage();
  const sent = [];
  const energy = { name: "energy", type: "hidden", value: "", closest: () => null };
  const buttons = ["3", "4"].map((v) => {
    const attrs = { "aria-pressed": "false" };
    let onClick;
    return {
      dataset: { energy: v },
      addEventListener: (event, fn) => { if (event === "click") onClick = fn; },
      setAttribute: (k, val) => { attrs[k] = val; },
      getAttribute: (k) => attrs[k],
      click: () => onClick()
    };
  });
  const elements = [energy];
  elements.energy = energy;
  const form = {
    dataset: { id: "7", userId: "1" },
    elements,
    addEventListener() {},
    querySelector: () => null,
    querySelectorAll: (selector) => selector === "[data-energy]" ? buttons : []
  };
  runScript("app.js", {
    window: { addEventListener() {} },
    document: {
      hidden: false,
      querySelectorAll: (selector) => selector === "form.day" ? [form] : [],
      querySelector: () => null,
      addEventListener() {}
    },
    sessionStorage, setTimeout: () => 1, clearTimeout() {},
    fetch: async (url, { body }) => {
      sent.push([url, body.get("name"), body.get("value")]);
      return { ok: true, json: async () => ({ ok: true, value: body.get("value") }) };
    }
  });
  await tick();

  buttons[1].click();
  await tick();
  assert.equal(energy.value, "4");
  assert.equal(buttons[1].getAttribute("aria-pressed"), "true");
  assert.deepEqual(sent, [["/days/7/field", "energy", "4"]]);
  assert.equal(sessionStorage.getItem("lifelog-draft-1-7-energy"), null);

  buttons[1].click();
  await tick();
  assert.equal(energy.value, "");
  assert.equal(buttons[1].getAttribute("aria-pressed"), "false");
  assert.deepEqual(sent, [["/days/7/field", "energy", "4"], ["/days/7/field", "energy", ""]]);
});

test("чипы тренировки и очистка блока обновляют сводку и поля", async () => {
  const sessionStorage = memoryStorage();
  const sent = [];
  const trainType = { name: "train_type", type: "text", value: "", closest: () => null, addEventListener() {} };
  const trainStart = { name: "train_start", type: "datetime-local", value: "", closest: () => null };
  const trainMin = { name: "train_minutes", type: "number", value: "30", closest: () => null };
  const stats = { textContent: "2 дня назад · за 7 дн: 1" };
  let clearClick;
  const clearBtn = { hidden: true, addEventListener: (e, fn) => { if (e === "click") clearClick = fn; } };
  let chipClick;
  const chipAttrs = { "aria-pressed": "false" };
  const chip = {
    dataset: { trainChip: "ноги" },
    addEventListener: (e, fn) => { if (e === "click") chipClick = fn; },
    setAttribute: (k, v) => { chipAttrs[k] = v; },
    getAttribute: (k) => chipAttrs[k]
  };
  const elements = [trainType, trainStart, trainMin];
  elements.train_type = trainType;
  elements.train_start = trainStart;
  elements.train_minutes = trainMin;
  const form = {
    dataset: { id: "7", userId: "1" },
    elements,
    addEventListener() {},
    querySelector: (s) => s === "[data-train-stats]" ? stats : s === "[data-clear-train]" ? clearBtn : null,
    querySelectorAll: (s) => s === "[data-train-chip]" ? [chip] : []
  };
  runScript("app.js", {
    window: { addEventListener() {} },
    document: {
      hidden: false,
      querySelectorAll: (s) => s === "form.day" ? [form] : [],
      querySelector: () => null,
      addEventListener() {}
    },
    sessionStorage, setTimeout: () => 1, clearTimeout() {},
    fetch: async (url, { body }) => {
      const name = body.get("name"), val = body.get("value");
      sent.push([name, val]);
      const hasTrain = val !== "" || (name === "train_type" && trainMin.value !== "");
      return {
        ok: true,
        json: async () => ({
          ok: true,
          value: val,
          train_stats: hasTrain ? "сегодня · за 7 дн: 2" : "2 дня назад · за 7 дн: 1",
          has_train: hasTrain
        })
      };
    }
  });
  await tick();

  chipClick();
  await tick();
  assert.equal(trainType.value, "ноги");
  assert.equal(chip.getAttribute("aria-pressed"), "true");
  assert.equal(stats.textContent, "сегодня · за 7 дн: 2");
  assert.equal(clearBtn.hidden, false);

  clearClick();
  await tick();
  await tick();
  assert.equal(trainType.value, "");
  assert.equal(trainMin.value, "");
  assert.equal(chip.getAttribute("aria-pressed"), "false");
  assert.equal(clearBtn.hidden, true);
  assert.equal(stats.textContent, "2 дня назад · за 7 дн: 1");
  assert.deepEqual(sent, [["train_type", "ноги"], ["train_type", ""], ["train_minutes", ""]]);
});

test("кнопка «+ время» вставляет таймстамп в отчёт и ставит его в очередь сохранения", async () => {
  const sessionStorage = memoryStorage();
  const sent = [];
  let timerFn;
  let focused = false;
  let caret = null;
  const report = {
    name: "report", value: "Утро", style: {}, scrollHeight: 120,
    dataset: { autogrow: "" },
    closest: () => null,
    addEventListener() {},
    focus() { focused = true; },
    setSelectionRange(a, b) { caret = [a, b]; }
  };
  let stampClick;
  const stampBtn = { addEventListener: (e, fn) => { if (e === "click") stampClick = fn; } };
  const elements = [report];
  elements.report = report;
  const form = {
    dataset: { id: "7", userId: "1" },
    elements,
    addEventListener() {},
    querySelector: (s) => s === "[data-stamp]" ? stampBtn : null,
    querySelectorAll: (s) => s === "textarea[data-autogrow]" ? [report] : []
  };
  runScript("app.js", {
    Date: class { getHours() { return 9; } getMinutes() { return 5; } static now() { return 1; } },
    window: { addEventListener() {} },
    document: {
      hidden: false,
      querySelectorAll: (s) => s === "form.day" ? [form] : [],
      querySelector: () => null,
      addEventListener() {}
    },
    sessionStorage,
    setTimeout: (fn) => { timerFn = fn; return 1; },
    clearTimeout() {},
    fetch: async (url, { body }) => {
      sent.push([body.get("name"), body.get("value")]);
      return { ok: true, json: async () => ({ ok: true, value: body.get("value") }) };
    }
  });
  await tick();
  assert.equal(report.style.height, "122px");

  stampClick();
  assert.equal(report.value, "Утро\n09:05 — ");
  assert.equal(focused, true);
  assert.deepEqual(caret, [report.value.length, report.value.length]);
  assert.notEqual(sessionStorage.getItem("lifelog-draft-1-7-report"), null);

  timerFn();
  await tick();
  assert.deepEqual(sent, [["report", "Утро\n09:05 — "]]);
});

test("кнопка активности переключается в 1 тап, обновляет счётчик и откатывается при ошибке", async () => {
  const sessionStorage = memoryStorage();
  const sent = [];
  let failNext = false;
  const cnt = { textContent: "2/7" };
  const attrs = { "aria-pressed": "false" };
  let onClick;
  const btn = {
    dataset: { activity: "5" },
    closest: () => null,
    querySelector: (s) => s === "[data-act-cnt]" ? cnt : null,
    addEventListener: (e, fn) => { if (e === "click") onClick = fn; },
    setAttribute: (k, v) => { attrs[k] = v; },
    getAttribute: (k) => attrs[k]
  };
  const form = {
    dataset: { id: "7", userId: "1" },
    elements: [],
    addEventListener() {},
    querySelector: () => null,
    querySelectorAll: (s) => s === "[data-activity]" ? [btn] : []
  };
  runScript("app.js", {
    window: { addEventListener() {} },
    document: {
      hidden: false,
      querySelectorAll: (s) => s === "form.day" ? [form] : [],
      querySelector: () => null,
      addEventListener() {}
    },
    sessionStorage, setTimeout: () => 1, clearTimeout() {},
    fetch: async (url, { body }) => {
      sent.push([url, body.get("activity_id")]);
      if (failNext) return { ok: false, status: 500, json: async () => ({ error: "boom" }) };
      return { ok: true, json: async () => ({ ok: true, done: true, last7: 3 }) };
    }
  });
  await tick();

  onClick();
  await tick();
  assert.equal(btn.getAttribute("aria-pressed"), "true");
  assert.equal(cnt.textContent, "3/7");
  assert.deepEqual(sent, [["/days/7/activity", "5"]]);

  failNext = true;
  onClick();
  await tick();
  assert.equal(btn.getAttribute("aria-pressed"), "true");
  assert.equal(cnt.textContent, "3/7");
});

test("авторост отчёта не сбрасывает высоту в auto при наборе и фиксирует родителя при сжатии на blur", async () => {
  const sessionStorage = memoryStorage();
  const heightWrites = [];
  const parentLocks = [];
  let curHeight = "";
  let scrollH = 400;
  let clientH = 400;
  let offsetH = 402;
  const listeners = {};
  const parent = {
    offsetHeight: 440,
    style: {
      set minHeight(v) { parentLocks.push(v); },
      get minHeight() { return parentLocks[parentLocks.length - 1] || ""; }
    }
  };
  const report = {
    name: "report",
    value: "Длинный текст",
    dataset: { autogrow: "" },
    parentElement: parent,
    scrollTop: 0,
    get scrollHeight() { return scrollH; },
    get clientHeight() { return clientH; },
    get offsetHeight() { return offsetH; },
    style: {
      set height(v) {
        heightWrites.push(v);
        curHeight = v;
        if (v.endsWith("px")) {
          const px = parseInt(v, 10);
          offsetH = px;
          clientH = px - 2;
        }
      },
      get height() { return curHeight; }
    },
    closest: () => null,
    addEventListener: (e, fn) => { listeners[e] = fn; }
  };
  const elements = [report];
  elements.report = report;
  const form = {
    dataset: { id: "7", userId: "1" },
    elements,
    addEventListener() {},
    querySelector: () => null,
    querySelectorAll: (s) => (s.startsWith("textarea") ? [report] : [])
  };
  runScript("app.js", {
    window: { addEventListener() {} },
    document: {
      hidden: false,
      querySelectorAll: (s) => s === "form.day" ? [form] : [],
      querySelector: () => null,
      addEventListener() {}
    },
    sessionStorage,
    setTimeout: () => 1,
    clearTimeout() {},
    fetch: async () => ({ ok: true, json: async () => ({ ok: true, value: report.value }) })
  });
  await tick();

  // После инициализации очищаем лог записей высоты.
  assert.equal(curHeight, "402px");
  heightWrites.length = 0;
  parentLocks.length = 0;

  // Набор / Т9 без новой строки: никаких записей в style.height (и никакого "auto").
  listeners.input();
  assert.deepEqual(heightWrites, []);

  // Новая строка: растём напрямую до 430px без сброса в "auto" и сбрасываем scrollTop.
  scrollH = 428;
  report.scrollTop = 26;
  listeners.input();
  assert.deepEqual(heightWrites, ["430px"]);
  assert.equal(report.scrollTop, 0);

  // Удаление строк и уход из поля (blur): сжимается с блокировкой minHeight родителя.
  heightWrites.length = 0;
  parentLocks.length = 0;
  scrollH = 200;
  listeners.blur();
  assert.deepEqual(heightWrites, ["auto", "202px"]);
  assert.deepEqual(parentLocks, ["440px", ""]);
});

test("пара дата+время подставляет дату при вводе времени, сохраняет и синхронизирует «сейчас» и очистку", async () => {
  const sessionStorage = memoryStorage();
  const sent = [];
  function makePair(name, dateVal, timeVal, required, baseDate, baseTime) {
    const pair = {
      dataset: { dt: name, baseDate: baseDate || "", baseTime: baseTime || "" },
      hidden: { name, type: "hidden", value: dateVal && timeVal ? `${dateVal}T${timeVal}` : "", closest: () => null },
      date: { name: `${name}_date`, type: "date", value: dateVal, required: !!required, closest: (s) => s === "[data-dt]" ? pair : null },
      time: { name: `${name}_time`, type: "time", value: timeVal, required: !!required, closest: (s) => s === "[data-dt]" ? pair : null },
      querySelector(s) {
        if (s === "input[type=hidden]") return this.hidden;
        if (s === "input[type=date]") return this.date;
        if (s === "input[type=time]") return this.time;
        return null;
      }
    };
    return pair;
  }

  const wake = makePair("wake_at", "2026-12-17", "14:41", true);
  const bed = makePair("bed_at", "", "", false, "2026-12-17", "14:41");
  const train = makePair("train_start", "", "", false, "2026-12-17", "14:41");
  const pairs = { wake_at: wake, bed_at: bed, train_start: train };

  let clearBedClick;
  const clearBedBtn = { hidden: true, dataset: { dtClear: "bed_at" }, addEventListener: (e, fn) => { if (e === "click") clearBedClick = fn; } };
  let nowTrainClick;
  const nowTrainBtn = { dataset: { now: "train_start" }, addEventListener: (e, fn) => { if (e === "click") nowTrainClick = fn; } };
  const clearTrainBtn = { hidden: true, dataset: { dtClear: "train_start" }, addEventListener() {} };
  const clearBtns = { bed_at: clearBedBtn, train_start: clearTrainBtn };

  const formListeners = {};
  const elements = [wake.hidden, wake.date, wake.time, bed.hidden, bed.date, bed.time, train.hidden, train.date, train.time];
  elements.wake_at = wake.hidden;
  elements.bed_at = bed.hidden;
  elements.train_start = train.hidden;

  const form = {
    dataset: { id: "7", userId: "1" },
    elements,
    addEventListener: (e, fn) => { formListeners[e] = fn; },
    querySelector: (s) => {
      const mDt = s.match(/^\[data-dt="(.+)"\]$/);
      if (mDt) return pairs[mDt[1]] || null;
      const mClr = s.match(/^\[data-dt-clear="(.+)"\]$/);
      if (mClr) return clearBtns[mClr[1]] || null;
      return null;
    },
    querySelectorAll: (s) => {
      if (s === "[data-dt]") return [wake, bed, train];
      if (s === "[data-dt-clear]") return [clearBedBtn, clearTrainBtn];
      if (s === "[data-now]") return [nowTrainBtn];
      return [];
    }
  };

  runScript("app.js", {
    window: { addEventListener() {} },
    document: {
      hidden: false,
      querySelectorAll: (s) => s === "form.day" ? [form] : [],
      querySelector: () => null,
      addEventListener() {}
    },
    sessionStorage,
    setTimeout: () => 1,
    clearTimeout() {},
    fetch: async (url, { body }) => {
      const name = body.get("name");
      const val = body.get("value");
      sent.push([name, val]);
      const ret = val === "now" ? "2026-12-17T21:45" : val;
      return { ok: true, json: async () => ({ ok: true, value: ret }) };
    }
  });
  await tick();

  // 1. Меняем только время подъёма → отправляется wake_at целиком.
  wake.time.value = "13:30";
  formListeners.change({ target: wake.time });
  await tick();
  assert.equal(wake.hidden.value, "2026-12-17T13:30");
  assert.deepEqual(sent[0], ["wake_at", "2026-12-17T13:30"]);

  // 2. Вводим только время отбоя 04:15 (раньше подъёма 13:30) → дата автоматически ставится на следующие сутки.
  bed.time.value = "04:15";
  formListeners.change({ target: bed.time });
  await tick();
  assert.equal(bed.date.value, "2026-12-18");
  assert.equal(bed.hidden.value, "2026-12-18T04:15");
  assert.equal(clearBedBtn.hidden, false);
  assert.deepEqual(sent[1], ["bed_at", "2026-12-18T04:15"]);

  // 3. Очистка отбоя кнопкой очищает дату, время и сохраняет "".
  clearBedClick();
  await tick();
  assert.equal(bed.date.value, "");
  assert.equal(bed.time.value, "");
  assert.equal(bed.hidden.value, "");
  assert.equal(clearBedBtn.hidden, true);
  assert.deepEqual(sent[2], ["bed_at", ""]);

  // 4. Кнопка «сейчас» для начала тренировки раскладывает ответ сервера в date и time.
  nowTrainClick();
  await tick();
  assert.equal(train.date.value, "2026-12-17");
  assert.equal(train.time.value, "21:45");
  assert.equal(clearTrainBtn.hidden, false);
  assert.deepEqual(sent[3], ["train_start", "now"]);
});
