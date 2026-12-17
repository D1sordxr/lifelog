// Автосохранение полей дня. Без фреймворков.
(window.lifelogReady || Promise.resolve(true)).then(function (ready) {
  "use strict";
  if (!ready) return;

  // --- Telegram Mini App ---
  var tg = window.Telegram && window.Telegram.WebApp;
  if (!(tg && tg.initData)) tg = null;
  if (tg) {
    tg.onEvent("themeChanged", function () { document.documentElement.dataset.theme = tg.colorScheme; });
    if (location.pathname !== "/" && tg.BackButton) {
      tg.BackButton.show();
      tg.BackButton.onClick(function () {
        if (history.length > 1) history.back(); else location.href = "/";
      });
    }
  }

  function flash(st, text, cls) {
    if (!st) return;
    st.textContent = text;
    st.className = "st show " + (cls || "");
    clearTimeout(st._t);
    if (cls === "ok") st._t = setTimeout(function () { st.classList.remove("show"); }, 1800);
  }

  function addDaysISO(dateStr, delta) {
    var p = dateStr.split("-");
    if (p.length !== 3) return dateStr;
    var d = new Date(Date.UTC(parseInt(p[0], 10), parseInt(p[1], 10) - 1, parseInt(p[2], 10) + delta));
    return d.toISOString().slice(0, 10);
  }

  function dtParts(pair) {
    return {
      hidden: pair.querySelector("input[type=hidden]"),
      date: pair.querySelector("input[type=date]"),
      time: pair.querySelector("input[type=time]")
    };
  }

  function syncDTFromValue(root, name, value) {
    if (!root || !root.querySelector) return;
    var pair = root.querySelector('[data-dt="' + name + '"]');
    if (!pair) return;
    var p = dtParts(pair);
    var v = value || "";
    var i = v.indexOf("T");
    var d = i >= 0 ? v.slice(0, i) : "";
    var t = i >= 0 ? v.slice(i + 1, i + 6) : "";
    if (p.hidden) p.hidden.value = v;
    if (p.date) p.date.value = d;
    if (p.time) p.time.value = t;
    pair._lastHadTime = !!t;
    var clr = root.querySelector('[data-dt-clear="' + name + '"]');
    if (clr) clr.hidden = !v;
  }

  function readDT(pair, form, allowClear) {
    var p = dtParts(pair);
    if (!p.date || !p.time) return { ready: false, value: "" };
    var d = p.date.value;
    var t = p.time.value;
    if (t && !d) {
      var baseDate = pair.dataset.baseDate || "";
      var baseTime = pair.dataset.baseTime || "";
      if (form && form.elements && form.elements.wake_at && form.elements.wake_at.value) {
        var wi = form.elements.wake_at.value.indexOf("T");
        if (wi >= 0) {
          baseDate = form.elements.wake_at.value.slice(0, wi);
          baseTime = form.elements.wake_at.value.slice(wi + 1, wi + 6);
        }
      }
      if (baseDate) {
        d = (baseTime && t <= baseTime) ? addDaysISO(baseDate, 1) : baseDate;
        p.date.value = d;
      }
    }
    if (allowClear && !t && !p.time.required && pair._lastHadTime) {
      p.date.value = "";
      d = "";
    }
    if (d && t) {
      pair._lastHadTime = true;
      var val = d + "T" + t;
      if (p.hidden) p.hidden.value = val;
      return { ready: true, value: val };
    }
    if (allowClear && !d && !t && !p.time.required && !p.date.required) {
      pair._lastHadTime = false;
      if (p.hidden) p.hidden.value = "";
      return { ready: true, value: "" };
    }
    return { ready: false, value: "" };
  }

  document.querySelectorAll("form.day").forEach(function (form) {
    var url = "/days/" + form.dataset.id + "/field";
    var timers = {};
    var pending = {}; // поле → новое значение, ожидающее отправки
    var sending = {};
    var storagePrefix = "lifelog-draft-" + form.dataset.userId + "-" + form.dataset.id + "-";
    var revision = 0;

    function statusFor(el) {
      var f = el.closest(".field");
      return f ? f.querySelector(".st") : null;
    }

    function stage(el, value) {
      var entry = { el: el, value: value, draft: JSON.stringify([value, Date.now(), ++revision]) };
      pending[el.name] = entry;
      try { sessionStorage.setItem(storagePrefix + el.name, entry.draft); } catch (e) {}
    }

    function save(name, keepalive) {
      clearTimeout(timers[name]);
      delete timers[name];
      if (sending[name] || !pending[name]) return Promise.resolve();
      var entry = pending[name];
      delete pending[name];
      sending[name] = true;
      var el = entry.el;
      var st = statusFor(el);
      flash(st, "сохраняю…");
      var body = new URLSearchParams({ name: name, value: entry.value });
      return fetch(url, { method: "POST", body: body, credentials: "same-origin", keepalive: keepalive })
        .then(function (r) {
          return r.json().then(function (j) {
            if (!r.ok) {
              if (j.locked && !document.hidden) location.reload();
              throw new Error(j.error || ("HTTP " + r.status));
            }
            return j;
          });
        })
        .then(function (j) {
          var key = storagePrefix + name;
          try { if (sessionStorage.getItem(key) === entry.draft) sessionStorage.removeItem(key); } catch (e) {}
          if (pending[name]) return;
          if ((el.type === "hidden" || entry.value === "now" || document.activeElement !== el) && el.value !== j.value) el.value = j.value;
          syncDTFromValue(form, name, j.value);
          if (name === "train_type") showTrainChip(j.value);
          var w = form.querySelector("[data-wake]");
          if (w && j.wake_hm && w.textContent !== j.wake_hm) w.textContent = j.wake_hm;
          var s = form.querySelector("[data-sleep]");
          if (s && j.sleep && s.textContent !== j.sleep) s.textContent = j.sleep;
          var ts = form.querySelector("[data-train-stats]");
          if (ts && j.train_stats !== undefined && ts.textContent !== j.train_stats) ts.textContent = j.train_stats;
          var ct = form.querySelector("[data-clear-train]");
          if (ct && j.has_train !== undefined && ct.hidden !== !j.has_train) ct.hidden = !j.has_train;
          flash(st, "сохранено", "ok");
        })
        .catch(function (e) { flash(st, "ошибка: " + e.message, "err"); })
        .finally(function () {
          delete sending[name];
          if (pending[name] && !timers[name]) save(name, document.hidden);
        });
    }

    function saveValue(el, value) {
      stage(el, value);
      return save(el.name, false);
    }

    function showEnergy(value) {
      form.querySelectorAll("[data-energy]").forEach(function (button) {
        button.setAttribute("aria-pressed", String(button.dataset.energy === value));
      });
    }

    function showTrainChip(value) {
      var trimmed = (value || "").trim();
      form.querySelectorAll("[data-train-chip]").forEach(function (button) {
        button.setAttribute("aria-pressed", String(button.dataset.trainChip === trimmed));
      });
    }

    // При наборе (shrink=false) только растим высоту без сброса в "auto",
    // иначе iOS WebView при каждом input/T9 сжимает страницу и прокручивает её вверх-вниз.
    function grow(el, shrink) {
      if (!el || !el.style || typeof el.scrollHeight !== "number") return;
      var border = (typeof el.offsetHeight === "number" && typeof el.clientHeight === "number")
        ? (el.offsetHeight - el.clientHeight) : 2;
      if (!shrink && typeof el.clientHeight === "number" && el.clientHeight > 0) {
        if (el.scrollHeight > el.clientHeight + 1) {
          el.style.height = (el.scrollHeight + border) + "px";
          if (el.scrollTop) el.scrollTop = 0;
        }
        return;
      }
      var parent = el.parentElement;
      if (parent && parent.style && typeof parent.offsetHeight === "number" && parent.offsetHeight > 0) {
        parent.style.minHeight = parent.offsetHeight + "px";
      }
      var prev = el.style.height;
      el.style.height = "auto";
      var next = el.scrollHeight > 0 ? (el.scrollHeight + border) + "px" : prev;
      if (next) el.style.height = next;
      if (el.scrollTop) el.scrollTop = 0;
      if (parent && parent.style) parent.style.minHeight = "";
    }

    form.querySelectorAll("[data-dt]").forEach(function (pair) {
      var p = dtParts(pair);
      pair._lastHadTime = !!(p.time && p.time.value);
    });

    // Черновик живёт до успешного ответа, в том числе после ухода или блокировки.
    Array.prototype.forEach.call(form.elements, function (el) {
      if (!el.name) return;
      if (el.type !== "hidden" && el.closest && el.closest("[data-dt]")) return;
      try {
        var draft = sessionStorage.getItem(storagePrefix + el.name);
        if (draft === null) return;
        var value = JSON.parse(draft)[0];
        if (value !== "now") {
          el.value = value;
          syncDTFromValue(form, el.name, value);
        }
        if (el.name === "energy") showEnergy(value);
        if (el.name === "train_type") showTrainChip(value);
        if ((el.name === "train_type" || el.name === "train_start" || el.name === "train_minutes") && value && el.closest) {
          var inner = el.closest("details");
          if (inner) inner.open = true;
          var outer = inner && inner.parentElement && inner.parentElement.closest && inner.parentElement.closest("details");
          if (outer) outer.open = true;
        }
        pending[el.name] = { el: el, value: value, draft: draft };
        save(el.name, false);
      } catch (e) {}
    });

    form.addEventListener("input", function (e) {
      var pair = e.target && e.target.closest && e.target.closest("[data-dt]");
      if (pair) readDT(pair, form, false);
    });

    form.addEventListener("change", function (e) {
      var pair = e.target && e.target.closest && e.target.closest("[data-dt]");
      if (pair) {
        var p = dtParts(pair);
        var res = readDT(pair, form, true);
        var clr = form.querySelector('[data-dt-clear="' + pair.dataset.dt + '"]');
        if (clr && res.ready) clr.hidden = !res.value;
        if (res.ready && p.hidden) saveValue(p.hidden, res.value);
        return;
      }
      if (e.target.name && e.target.type !== "hidden") saveValue(e.target, e.target.value);
    });

    form.querySelectorAll("[data-dt-clear]").forEach(function (b) {
      b.addEventListener("click", function () {
        var name = b.dataset.dtClear;
        var el = form.elements[name];
        if (!el) return;
        syncDTFromValue(form, name, "");
        saveValue(el, "");
      });
    });

    // Сохраняем черновик сразу, а запрос откладываем до паузы в наборе.
    form.querySelectorAll("textarea, input[type=text], input[type=number]").forEach(function (el) {
      el.addEventListener("input", function () {
        if (el.dataset && el.dataset.autogrow !== undefined) grow(el, false);
        stage(el, el.value);
        clearTimeout(timers[el.name]);
        timers[el.name] = setTimeout(function () { save(el.name, false); }, 1200);
      });
    });

    form.querySelectorAll("textarea[data-autogrow]").forEach(function (el) {
      grow(el, true);
      if (el.dataset && el.dataset.autogrow !== undefined && el.addEventListener) {
        el.addEventListener("blur", function () { grow(el, true); });
      }
    });

    // Вставка текущего времени в отчёт.
    var report = form.elements.report;
    var stampBtn = form.querySelector("[data-stamp]");
    if (report && stampBtn) {
      stampBtn.addEventListener("click", function () {
        var now = new Date();
        var hm = String(now.getHours()).padStart(2, "0") + ":" + String(now.getMinutes()).padStart(2, "0");
        var prefix = report.value === "" || report.value.endsWith("\n") ? "" : "\n";
        report.value = report.value + prefix + hm + " — ";
        grow(report, false);
        if (report.focus) report.focus();
        if (report.setSelectionRange) {
          var end = report.value.length;
          report.setSelectionRange(end, end);
        }
        stage(report, report.value);
        clearTimeout(timers.report);
        timers.report = setTimeout(function () { save("report", false); }, 1200);
      });
    }

    function flush() {
      Object.keys(pending).forEach(function (name) { save(name, true); });
    }
    window.addEventListener("pagehide", flush);
    document.addEventListener("visibilitychange", function () { if (document.hidden) flush(); });

    // Кнопки «сейчас»: время ставит сервер.
    form.querySelectorAll("[data-now]").forEach(function (b) {
      b.addEventListener("click", function () { saveValue(form.elements[b.dataset.now], "now"); });
    });

    // Быстрые чипы типов тренировки и очистка блока.
    var trainType = form.elements.train_type;
    if (trainType) {
      trainType.addEventListener("input", function () { showTrainChip(trainType.value); });
      form.querySelectorAll("[data-train-chip]").forEach(function (b) {
        b.addEventListener("click", function () {
          var v = trainType.value.trim() === b.dataset.trainChip ? "" : b.dataset.trainChip;
          trainType.value = v;
          showTrainChip(v);
          saveValue(trainType, v);
        });
      });
    }
    var clearTrainBtn = form.querySelector("[data-clear-train]");
    if (clearTrainBtn) {
      clearTrainBtn.addEventListener("click", function () {
        var chain = Promise.resolve();
        ["train_type", "train_start", "train_minutes"].forEach(function (name) {
          var el = form.elements[name];
          if (!el) return;
          var had = el.value !== "" || pending[name];
          el.value = "";
          if (name === "train_start") syncDTFromValue(form, "train_start", "");
          if (name === "train_type") showTrainChip("");
          if (had) {
            stage(el, "");
            chain = chain.then(function () { return save(name, false); });
          }
        });
      });
    }

    // Энергия: повторное нажатие снимает выбор.
    var energy = form.elements.energy;
    form.querySelectorAll("[data-energy]").forEach(function (b) {
      b.addEventListener("click", function () {
        var v = energy.value === b.dataset.energy ? "" : b.dataset.energy;
        energy.value = v;
        showEnergy(v);
        saveValue(energy, v);
      });
    });

    // Активности: переключение в 1 тап и обновление счётчика за 7 дней.
    var actBusy = {};
    var actUrl = "/days/" + form.dataset.id + "/activity";
    form.querySelectorAll("[data-activity]").forEach(function (b) {
      b.addEventListener("click", function () {
        var aid = b.dataset.activity;
        if (actBusy[aid]) return;
        actBusy[aid] = true;
        var prev = b.getAttribute("aria-pressed") === "true";
        b.setAttribute("aria-pressed", String(!prev));
        var st = statusFor(b);
        flash(st, "сохраняю…");
        var body = new URLSearchParams({ activity_id: aid });
        fetch(actUrl, { method: "POST", body: body, credentials: "same-origin" })
          .then(function (r) {
            return r.json().then(function (j) {
              if (!r.ok) {
                if (j.locked && !document.hidden) location.reload();
                throw new Error(j.error || ("HTTP " + r.status));
              }
              return j;
            });
          })
          .then(function (j) {
            b.setAttribute("aria-pressed", String(!!j.done));
            var cnt = b.querySelector && b.querySelector("[data-act-cnt]");
            if (cnt && j.last7 !== undefined) cnt.textContent = j.last7 + "/7";
            flash(st, "сохранено", "ok");
          })
          .catch(function (e) {
            b.setAttribute("aria-pressed", String(prev));
            flash(st, "ошибка: " + e.message, "err");
          })
          .finally(function () { delete actBusy[aid]; });
      });
    });

    // Enter / «Готово» на клавиатуре не отправляет форму, а просто сохраняет поле.
    form.addEventListener("submit", function (e) {
      e.preventDefault();
      if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
    });
  });

  // Синхронизация пар дата+время в обычных формах (прошлый отбой на «Сегодня»).
  document.querySelectorAll("form:not(.day) [data-dt]").forEach(function (pair) {
    var f = pair.closest && pair.closest("form");
    pair.addEventListener("input", function () { readDT(pair, f, false); });
    pair.addEventListener("change", function () { readDT(pair, f, true); });
  });

  // Восстановление забытого отбоя за предыдущий день прямо на «Сегодня».
  var prevBedForm = document.querySelector("form[data-prev-bed]");
  if (prevBedForm) {
    prevBedForm.addEventListener("submit", function (e) {
      e.preventDefault();
      var pair = prevBedForm.querySelector("[data-dt]");
      if (pair) readDT(pair, prevBedForm, true);
      var input = prevBedForm.elements.bed_at;
      var st = prevBedForm.querySelector(".st");
      if (!input || !input.value) return;
      flash(st, "сохраняю…");
      var body = new URLSearchParams({ name: "bed_at", value: input.value });
      fetch("/days/" + prevBedForm.dataset.prevBed + "/field", { method: "POST", body: body, credentials: "same-origin" })
        .then(function (r) {
          return r.json().then(function (j) {
            if (!r.ok) {
              if (j.locked && !document.hidden) location.reload();
              throw new Error(j.error || ("HTTP " + r.status));
            }
            return j;
          });
        })
        .then(function () { location.reload(); })
        .catch(function (err) { flash(st, "ошибка: " + err.message, "err"); });
    });
  }

  // Если форма уже отправляется (кнопки «Встал»/«Лёг»), не даём нажать дважды.
  document.querySelectorAll("form:not(.day):not([data-prev-bed])").forEach(function (f) {
    f.addEventListener("submit", function (e) {
      if (f.dataset.confirm) {
        if (tg && tg.isVersionAtLeast("6.2")) {
          e.preventDefault();
          tg.showConfirm(f.dataset.confirm, function (ok) { if (ok) f.submit(); });
          return;
        }
        if (!confirm(f.dataset.confirm)) { e.preventDefault(); return; }
      }
      if (f.method.toLowerCase() === "post") {
        f.querySelectorAll("button").forEach(function (b) { setTimeout(function () { b.disabled = true; }, 0); });
      }
    });
  });

  // Экспорт внутри Telegram: файл качает сам клиент Telegram (без cookie),
  // поэтому берём у сервера короткоживущий токен для ссылки.
  var exportForm = document.querySelector("form.export");
  if (exportForm && tg && tg.isVersionAtLeast("8.0")) {
    exportForm.addEventListener("submit", function (e) {
      var btn = e.submitter;
      if (!btn || !btn.formAction) return;
      e.preventDefault();
      var path = new URL(btn.formAction).pathname; // /export.md
      var q = new URLSearchParams({ from: exportForm.elements.from.value, to: exportForm.elements.to.value });
      var body = new URLSearchParams(q);
      body.set("format", path.slice("/export.".length));
      fetch("/auth/download", { method: "POST", credentials: "same-origin", body: body })
        .then(function (r) { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
        .then(function (j) {
          q.set("dl", j.token);
          tg.downloadFile({ url: location.origin + path + "?" + q, file_name: "lifelog" + path.replace("/export", "") });
        })
        .catch(function (err) { tg.showAlert("Не удалось скачать: " + err.message); });
    });
  }

  // Определение часового пояса с устройства.
  var detectTZ = document.querySelector("[data-detect-tz]");
  if (detectTZ) {
    detectTZ.addEventListener("click", function () {
      var st = document.querySelector("[data-tz-status]");
      var tz = "";
      try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch (e) {}
      if (!tz) {
        flash(st, "не удалось определить", "err");
        return;
      }
      var input = detectTZ.form && detectTZ.form.elements.tz;
      if (input) input.value = tz;
      flash(st, tz + " — нажми «Сохранить»", "ok");
    });
  }

  // Копирование Markdown в буфер обмена.
  var copyBtn = document.querySelector("[data-copy-md]");
  if (copyBtn) {
    copyBtn.addEventListener("click", function () {
      var f = copyBtn.form;
      var st = document.querySelector("[data-copy-status]");
      var q = new URLSearchParams({ from: f.elements.from.value, to: f.elements.to.value, inline: "1" });
      var text = fetch("/export.md?" + q).then(function (r) {
        if (!r.ok) throw new Error("HTTP " + r.status);
        return r.text();
      });
      var done = function () { flash(st, "скопировано", "ok"); };
      var fail = function (e) { flash(st, "не удалось: " + e.message, "err"); };
      // Safari требует, чтобы запись в буфер начиналась прямо в обработчике нажатия.
      if (window.ClipboardItem && navigator.clipboard && navigator.clipboard.write) {
        navigator.clipboard.write([new ClipboardItem({ "text/plain": text.then(function (t) { return new Blob([t], { type: "text/plain" }); }) })]).then(done, fail);
      } else if (navigator.clipboard) {
        text.then(function (t) { return navigator.clipboard.writeText(t); }).then(done, fail);
      } else {
        fail(new Error("буфер обмена недоступен"));
      }
    });
  }
});
