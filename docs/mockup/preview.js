"use strict";

// 仕様確認で各状態を何度でも比較できるよう、ゲーム処理を持たない固定表示に限定する。
const previewStates = {
  ready: [["normal", "ログイン済み"], ["guest", "ゲスト"], ["error", "開始できない場合"]],
  countdown: [["3", "カウント 3"], ["2", "カウント 2"], ["1", "カウント 1"]],
  playing: [["normal", "通常"], ["miss", "ミス表示"], ["ime", "IME 変換中"], ["unfocused", "フォーカスなし"]],
  finished: [["saving", "送信中"], ["saved", "保存済み"], ["save-error", "保存失敗"], ["empty", "無入力"], ["guest", "ゲスト"], ["limit", "保存上限超過"]],
  guide: [],
  mypage: [["normal", "通常"], ["few-results", "練習結果が10件未満"], ["results-empty", "練習結果なし・文字別あり"], ["large-count", "大きい件数"], ["empty", "すべて空"], ["alphabet-only", "英字のみ"], ["kana-only", "平仮名のみ"], ["verifying", "本人確認中"], ["loading", "成績読込中"], ["results-loading", "練習結果のみ読込中"], ["identity-error", "本人確認失敗"], ["stats-error", "成績取得失敗"], ["results-error", "練習結果のみ取得失敗"], ["unauthorized", "未認証"]],
  account: [["normal", "通常"], ["invalid", "入力不正"], ["credentials", "認証失敗・パスワード不一致"], ["taken", "登録済み ID"], ["rate", "回数制限"], ["conflict", "別タブと競合"], ["error", "通信失敗"]],
};

const screenNames = { ready: "設定", countdown: "カウントダウン", playing: "プレイ", finished: "結果", guide: "使い方", mypage: "マイページ", account: "アカウント" };
let currentScreen = "ready";
let duration = 120;
let signedIn = true;
let loginId = "practice_1";
let accountMode = "login";
let accountReturn = "ready";
let accountTrigger = null;
let accountReturnState = null;
let registeredSample = false;
let pageGeneration = 0;
let automaticMypageGeneration = null;
let resultSaveTimer = null;
const tableSorts = {
  alphabet: { column: 0, direction: "ascending" },
  kana: { column: 0, direction: "ascending" },
};

// 個人情報を扱わず、境界値も確認できる固定データだけをメモリー上で表示する。
// 件数は Number の安全な整数範囲を超えても桁を保つため、十進文字列のまま扱う。
const alphabetSamples = [
  ["a", "97.9", "6.7", "328"],
  ["k", "100.0", "10.0", "1"],
  ["n", "100.0", "10.0", "1"],
  ["q", "0.0", null, "1"],
  ["z", "100.0", "0.0", "1"],
];
const kanaSamples = [
  ["か", "0.0", "5.0", "1", "1", "0"],
  ["ん", "100.0", "10.0", "1", "1", "1"],
  ["きゃ", "90.0", "6.7", "10", "10", "9"],
  ["っ", "0.0", "0.0", "1", "1", "0"],
];

// API の返却順を再現し、文字別の並べ替え条件から独立した履歴として扱う。
const recentResultSamples = [
  ["2027-01-02T10:30:00+09:00", "60", "240", "10", "96.0", "4.0", "3"],
  ["2027-01-02T10:20:00+09:00", "120", "360", "40", "90.0", "3.0", "6"],
  ["2027-01-02T10:10:00+09:00", "240", "720", "80", "90.0", "3.0", "12"],
  ["2027-01-01T23:50:00+09:00", "60", "210", "0", "100.0", "3.5", "3"],
  ["2027-01-01T21:30:00+09:00", "120", "420", "20", "95.5", "3.5", "7"],
  ["2027-01-01T19:15:00+09:00", "60", "180", "20", "90.0", "3.0", "3"],
  ["2027-01-01T16:40:00+09:00", "240", "600", "0", "100.0", "2.5", "10"],
  ["2026-12-31T22:10:00+09:00", "120", "300", "10", "96.8", "2.5", "5"],
  ["2026-12-31T18:05:00+09:00", "60", "120", "30", "80.0", "2.0", "2"],
  ["2026-12-31T15:00:00+09:00", "60", "0", "1", "0.0", "0.0", "0"],
];

// 拗音の途中で改行されないよう、出題単位ごとに表示する。
// 「っめ」のガイドは、未入力時に子音重ねを優先する入力仕様に合わせて「mme」とする。
const sampleUnits = [
  ["ぬ", "nu"], ["きゃ", "kya"], ["ほ", "ho"], ["っ", "m"], ["め", "me"],
  ["ざ", "za"], ["みゅ", "myu"], ["せ", "se"], ["りゃ", "rya"], ["と", "to"],
  ["へ", "he"], ["びょ", "byo"], ["にゃ", "nya"], ["む", "mu"], ["そ", "so"],
  ["ぱ", "pa"], ["ちゅ", "chu"], ["ね", "ne"], ["ぎょ", "gyo"], ["わ", "wa"],
];

function renderQuestion() {
  const kanaRow = document.querySelector(".kana-row");
  const romanRow = document.querySelector(".roman-row");
  sampleUnits.forEach(([letter, spelling], index) => {
    const kanaUnit = document.createElement("span");
    kanaUnit.className = "question-unit";
    kanaUnit.textContent = letter;
    if (index < 2) kanaUnit.classList.add("kana-done");
    if (index === 2) kanaUnit.classList.add("kana-active");
    kanaRow.append(kanaUnit);

    const romanUnit = document.createElement("span");
    romanUnit.className = "question-unit";
    if (index < 2) romanUnit.classList.add("roman-done");
    if (index === 2) {
      const accepted = document.createElement("span");
      accepted.className = "roman-done";
      accepted.textContent = spelling[0];
      const active = document.createElement("span");
      active.className = "roman-active";
      active.textContent = spelling.slice(1);
      romanUnit.append(accepted, active);
    } else {
      romanUnit.textContent = spelling;
    }
    romanRow.append(romanUnit);
  });
}

function updateDuration() {
  document.querySelectorAll(".selected-duration").forEach(node => { node.textContent = duration; });
  // 残り時間も固定例とし、60 秒選択時にサンプルの 87 秒が上限を超えないようにする。
  const remaining = duration === 60 ? 43 : duration === 240 ? 174 : 87;
  document.querySelector(".time-remaining strong").textContent = remaining;
  document.querySelector(".time-track").setAttribute("aria-label", `残り時間 ${remaining} 秒`);
  document.getElementById("time-track-fill").style.width = `${remaining / duration * 100}%`;
}

function updateState() {
  const selected = document.getElementById("preview-state").value;
  const error = document.getElementById("sample-error");
  if (error) error.remove();
  if (currentScreen === "ready") renderReady();
  if (currentScreen === "ready" && selected === "error") {
    const notice = document.createElement("p");
    notice.id = "sample-error";
    notice.className = "inline-error";
    notice.textContent = "練習を開始できませんでした。もう一度お試しください。";
    document.getElementById("screen-ready").prepend(notice);
  }
  if (currentScreen === "countdown") document.getElementById("countdown-number").textContent = selected;
  const isMiss = currentScreen === "playing" && selected === "miss";
  document.getElementById("typing-area").classList.toggle("is-miss", isMiss);
  document.getElementById("miss-feedback").hidden = !isMiss;
  if (currentScreen === "playing") {
    const status = document.getElementById("input-status");
    status.classList.toggle("is-warning", ["ime", "unfocused"].includes(selected));
    document.getElementById("input-status-text").textContent = selected === "ime"
      ? "IME をオフにして、半角英数で入力してください。"
      : selected === "unfocused"
        ? "入力領域を選択して続けてください。時間は進み続けています。"
        : "半角英数で入力してください。";
  }
  if (currentScreen === "finished") {
    const empty = selected === "empty";
    document.getElementById("result-kps").textContent = empty ? "0.0" : (360 / duration).toFixed(1);
    document.getElementById("result-accuracy").textContent = empty ? "0.0" : "90.0";
    document.getElementById("result-correct").textContent = empty ? "0" : "360";
    document.getElementById("result-miss").textContent = empty ? "0" : "40";
    document.getElementById("result-completed").textContent = empty ? "0" : "6";
    document.getElementById("accuracy-fill").style.width = empty ? "0%" : "90%";
    renderResultSave(selected);
  }
  if (currentScreen === "mypage") renderMypage(selected);
  if (currentScreen === "account") renderAccountError(selected);
  const headerButton = document.getElementById("header-account-button");
  headerButton.textContent = signedIn ? "マイページ" : currentScreen === "ready" ? "ログイン\n新規登録" : "ログイン";
  headerButton.hidden = !(currentScreen === "ready"
    || (currentScreen === "finished" && (signedIn ? selected === "saved" : selected === "guest")));
}

function showScreen(name, moveFocus = false, initialState = null) {
  if (!Object.hasOwn(previewStates, name)) name = "ready";
  // 同じ結果のタブを再度押しても、保存を再開したり待ち時間を延ばしたりしない。
  if (name === "finished" && currentScreen === "finished" && initialState === null) return;
  cancelResultSave();
  const automaticallySave = name === "finished" && signedIn && initialState === null;
  pageGeneration += 1;
  clearPasswords();
  setNotice("ready-notice", "");
  if (currentScreen === "mypage" && name !== "mypage") {
    document.getElementById("recent-results-rows").replaceChildren();
    document.getElementById("alphabet-rows").replaceChildren();
    document.getElementById("kana-rows").replaceChildren();
  }
  if (name === "mypage") {
    for (const table of Object.keys(tableSorts)) tableSorts[table] = { column: 0, direction: "ascending" };
  }
  currentScreen = name;
  document.querySelectorAll(".screen").forEach(node => { node.hidden = node.id !== `screen-${name}`; });
  document.querySelectorAll("[data-screen]").forEach(button => {
    if (button.dataset.screen === name) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  });
  const stateSelect = document.getElementById("preview-state");
  stateSelect.replaceChildren(...previewStates[name].map(([value, text]) => new Option(text, value)));
  if (["ready", "finished"].includes(name) && !signedIn) stateSelect.value = "guest";
  else if (initialState !== null) stateSelect.value = initialState;
  document.getElementById("state-control").hidden = stateSelect.options.length === 0;
  const hint = document.getElementById("preview-controls-hint");
  hint.hidden = name !== "countdown";
  hint.textContent = "数字は自動で進みません。表示状態から切り替えます。";
  document.getElementById("screen-announcement").textContent = `${screenNames[name]}画面を表示しています。${name === "finished" ? "数値はサンプルです。" : "画面モックのため自動進行しません。"}`;
  updateDuration();
  updateState();
  if (automaticallySave) startResultSave();
  // タブで見比べる際は操作位置を維持し、アプリ内の操作時だけ仕様のフォーカス先へ移す。
  if (moveFocus) {
    const focusTarget = { ready: "start-prompt", countdown: "countdown-title", playing: "typing-area", finished: "result-title", guide: "guide", mypage: "mypage-title", account: "account-password" }[name];
    const target = document.getElementById(focusTarget);
    if (name === "countdown") target.tabIndex = -1;
    target.focus({ preventScroll: true });
  }
}


function actionButton(text, className, action) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = className;
  button.textContent = text;
  button.addEventListener("click", action);
  return button;
}

function renderReady() {
  const account = document.getElementById("ready-account");
  const label = document.createElement("span");
  label.textContent = signedIn ? loginId : "ログインすると練習結果を自動保存";
  account.replaceChildren(label);
  if (signedIn) {
    const note = document.createElement("p");
    note.className = "account-save-note";
    note.textContent = "練習結果は終了時に自動保存されます";
    account.append(note);
  }
}


function sortRows(rows, { column, direction }) {
  const order = direction === "ascending" ? 1 : -1;
  return rows.map((values, sourceIndex) => ({ values, sourceIndex })).sort((left, right) => {
    if (column === 0) return (left.sourceIndex - right.sourceIndex) * order;
    const leftValue = left.values[column];
    const rightValue = right.values[column];
    // 同値は降順でも出題順を保ち、未計測は方向によらず末尾に固定する。
    if (leftValue === null || rightValue === null) {
      if (leftValue === rightValue) return left.sourceIndex - right.sourceIndex;
      return leftValue === null ? 1 : -1;
    }
    // 同じ列は小数桁数が統一されているので、整数として比べれば大きな速度・件数も桁落ちしない。
    const leftNumber = BigInt(leftValue.replace(".", ""));
    const rightNumber = BigInt(rightValue.replace(".", ""));
    const comparison = leftNumber < rightNumber ? -1 : leftNumber > rightNumber ? 1 : 0;
    return comparison === 0 ? left.sourceIndex - right.sourceIndex : comparison * order;
  }).map(({ values }) => values);
}

function renderSortHeaders() {
  document.querySelectorAll("[data-sort-table]").forEach(button => {
    const sort = tableSorts[button.dataset.sortTable];
    const selected = sort.column === Number(button.dataset.sortColumn);
    const heading = button.closest("th");
    if (selected) heading.setAttribute("aria-sort", sort.direction);
    else heading.removeAttribute("aria-sort");
    button.querySelector(".sort-indicator").textContent = selected ? (sort.direction === "ascending" ? "↑" : "↓") : "↕";
  });
}

function renderRows(id, rows) {
  const body = document.getElementById(id);
  body.replaceChildren(...rows.map(values => {
    const row = document.createElement("tr");
    values.forEach((value, index) => {
      const cell = document.createElement(index === 0 ? "th" : "td");
      if (index === 0) cell.scope = "row";
      if (value === null) {
        const dash = document.createElement("span");
        dash.setAttribute("aria-hidden", "true");
        dash.textContent = "—";
        const spoken = document.createElement("span");
        spoken.className = "sr-only";
        spoken.textContent = "計測なし";
        cell.append(dash, spoken);
      } else cell.textContent = value;
      row.append(cell);
    });
    return row;
  }));
}

function renderRecentResults(state, confirmed) {
  document.getElementById("recent-results").hidden = !confirmed;
  const loading = ["loading", "results-loading"].includes(state);
  const failed = state === "results-error";
  const empty = ["empty", "results-empty"].includes(state);
  const showRows = confirmed && !loading && !failed && !empty;
  const feedback = document.getElementById("recent-results-feedback");
  feedback.hidden = !confirmed || (!loading && !failed);
  feedback.classList.toggle("is-loading", loading);
  feedback.classList.toggle("is-error", failed);
  const message = document.createElement("p");
  message.textContent = loading ? "練習結果を読み込み中" : failed ? "練習結果を取得できませんでした" : "";
  feedback.replaceChildren(message);
  if (failed) feedback.append(actionButton("再試行", "quiet-button", () => openMypage()));
  document.getElementById("recent-results-empty").hidden = !confirmed || !empty;
  document.getElementById("recent-results-table-wrap").hidden = !showRows;
  const samples = state === "few-results" ? recentResultSamples.slice(0, 3) : recentResultSamples;
  renderRows("recent-results-rows", showRows ? samples : []);
  document.querySelectorAll("#recent-results-rows th").forEach(cell => {
    const time = document.createElement("time");
    time.dateTime = cell.textContent;
    // 実行端末のタイムゾーンに左右されないよう、JST の固定サンプルをそのまま表示する。
    time.textContent = cell.textContent.slice(0, 19).replaceAll("-", "/").replace("T", " ");
    cell.replaceChildren(time);
  });
}

function renderMypage(state, preserveRecentResults = false) {
  const confirmed = !["verifying", "identity-error", "unauthorized"].includes(state);
  const hasStats = ["normal", "few-results", "results-empty", "results-loading", "results-error", "large-count", "empty", "alphabet-only", "kana-only"].includes(state);
  if (!preserveRecentResults) renderRecentResults(state, confirmed);
  document.getElementById("mypage-identity").hidden = !confirmed;
  document.getElementById("mypage-login-id").textContent = confirmed ? loginId : "";
  document.getElementById("account-management").hidden = !confirmed;
  document.getElementById("mypage-stats").hidden = !hasStats;
  const feedback = document.getElementById("mypage-feedback");
  feedback.hidden = hasStats;
  const messages = {
    verifying: "アカウントを確認中", loading: "成績を読み込み中",
    "identity-error": "アカウントを確認できませんでした", "stats-error": "成績を取得できませんでした",
    unauthorized: "ログインしてください",
  };
  const message = document.createElement("p");
  message.textContent = messages[state] || "";
  feedback.replaceChildren(message);
  feedback.classList.toggle("is-error", ["identity-error", "stats-error"].includes(state));
  feedback.classList.toggle("is-loading", ["verifying", "loading"].includes(state));
  if (["identity-error", "stats-error"].includes(state)) {
    feedback.append(actionButton("再試行", "quiet-button", () => openMypage()));
  }
  if (state === "unauthorized") {
    feedback.append(actionButton("ログイン", "primary-button", event => openAccount("login", "mypage", event.currentTarget)));
  }
  const bothEmpty = state === "empty";
  document.getElementById("stats-empty").hidden = !bothEmpty;
  for (const [type, samples, only] of [["alphabet", alphabetSamples, "kana-only"], ["kana", kanaSamples, "alphabet-only"]]) {
    const empty = state === only;
    document.getElementById(`${type}-card`).hidden = bothEmpty;
    document.getElementById(`${type}-empty`).hidden = !empty;
    document.getElementById(`${type}-table-wrap`).hidden = empty;
    const rows = state === "large-count" && type === "alphabet"
      ? samples.map((row, index) => index === 0 ? ["a", "100.0", "6.7", "9007199254740993"] : row)
      : samples;
    renderRows(`${type}-rows`, hasStats && !bothEmpty && !empty ? sortRows(rows, tableSorts[type]) : []);
  }
  renderSortHeaders();
  if (hasStats) document.getElementById("screen-announcement").textContent = "マイページの成績を表示しました。数値はサンプルです。";
}

function selectState(value) {
  document.getElementById("preview-state").value = value;
  updateState();
}

function openMypage() {
  showScreen("mypage", true, "verifying");
  const generation = pageGeneration;
  automaticMypageGeneration = generation;
  // 読込順だけを再現し、画面切替後や表示状態の手動変更後に古いサンプルを戻さない。
  setTimeout(() => {
    if (generation !== pageGeneration || currentScreen !== "mypage") return;
    if (!signedIn) { selectState("unauthorized"); return; }
    selectState("loading");
    setTimeout(() => {
      if (generation === pageGeneration && currentScreen === "mypage") selectState(registeredSample ? "empty" : "normal");
    }, 400);
  }, 400);
}

function cancelResultSave() {
  clearTimeout(resultSaveTimer);
  resultSaveTimer = null;
}

function startResultSave() {
  const state = document.getElementById("preview-state").value;
  if (currentScreen !== "finished" || !signedIn || resultSaveTimer !== null || !["saving", "save-error"].includes(state)) return;
  selectState("saving");
  const generation = pageGeneration;
  // 描画と保存開始を分け、手動で選んだ送信中の表示は固定サンプルとして維持する。
  resultSaveTimer = setTimeout(() => {
    resultSaveTimer = null;
    if (generation !== pageGeneration || currentScreen !== "finished" || !signedIn) return;
    registeredSample = false;
    selectState("saved");
  }, 400);
}

function renderResultSave(state) {
  const container = document.getElementById("result-save");
  const message = document.createElement("p");
  message.setAttribute("role", "status");
  container.replaceChildren(message);
  if (state === "guest" || !signedIn) {
    message.textContent = "ゲストの成績は保存されません。";
  } else if (state === "empty") {
    message.textContent = "入力がないため、成績は保存されません。";
  } else if (state === "limit") {
    message.textContent = "文字別の保存上限を超えたため、今回の成績は保存できません";
  } else if (state === "saved") {
    message.className = "saved-message";
    message.textContent = "✓ 保存済み";
    container.append(actionButton("マイページで成績を見る", "inline-link", () => openMypage()));
  } else if (state === "saving") {
    message.textContent = "成績を保存中";
  } else if (state === "save-error") {
    message.textContent = "成績を保存できませんでした。もう一度お試しください。";
    container.append(actionButton("再送", "quiet-button", () => startResultSave()));
  }
}

function clearPasswords() {
  for (const id of ["account-password", "account-new-password"]) document.getElementById(id).value = "";
}

function setNotice(id, text) {
  const notice = document.getElementById(id);
  notice.textContent = text;
  notice.hidden = !text;
}

function openAccount(mode, from, trigger, notice = "", carriedId = "") {
  if (currentScreen !== "account") {
    const returnState = currentScreen === from ? document.getElementById("preview-state").value : null;
    // フォームへの離脱で自動読込のタイマーを破棄するため、取消後は確認済みサンプルへ戻す。
    // 手動で選んだ読込表示は世代が異なるので、そのまま比較できる状態を維持する。
    accountReturnState = from === "mypage" && returnState === "loading" && pageGeneration === automaticMypageGeneration
      ? (registeredSample ? "empty" : "normal") : returnState;
  }
  accountMode = mode;
  accountReturn = from;
  accountTrigger = trigger;
  showScreen("account");
  const allowedStates = previewStates.account.filter(([value]) => {
    if (mode === "register") return !["credentials", "conflict"].includes(value);
    return value !== "taken";
  });
  document.getElementById("preview-state").replaceChildren(...allowedStates.map(([value, text]) => new Option(text, value)));
  const titles = { login: "ログイン", register: "新規登録", password: "パスワードを変更", delete: "アカウントを削除" };
  document.getElementById("account-title").textContent = titles[mode];
  document.getElementById("account-submit").textContent = titles[mode];
  document.getElementById("account-submit").classList.toggle("danger-button", mode === "delete");
  document.getElementById("account-description").textContent = mode === "delete"
    ? "アカウントと保存済みの成績が削除されます。この操作は取り消せません。"
    : mode === "password" ? "変更するとすべての端末でログアウトされます。" : "";
  document.getElementById("login-id-field").hidden = ["password", "delete"].includes(mode);
  document.getElementById("account-login-id").value = carriedId;
  document.getElementById("password-label").textContent = ["password", "delete"].includes(mode) ? "現在のパスワード" : "パスワード";
  document.getElementById("new-password-field").hidden = mode !== "password";
  document.getElementById("account-switch").hidden = mode !== "login";
  setNotice("account-notice", notice);
  document.getElementById(["login", "register"].includes(mode) ? "account-login-id" : "account-password").focus();
}

function renderAccountError(state) {
  const messages = {
    invalid: "入力内容を確認してください。ログイン ID は 3〜50 文字、パスワードは 8〜128 文字です。",
    credentials: accountMode === "login" ? "ログイン ID またはパスワードが正しくありません。" : "現在のパスワードが正しくありません。",
    taken: "このログイン ID は登録済みです。別の ID をお試しください。",
    rate: "操作の回数が上限に達しました。しばらく待ってからお試しください。",
    conflict: "別のタブでアカウントを操作中です。もう一度お試しください。",
    error: "操作を完了できませんでした。もう一度お試しください。",
  };
  setNotice("account-error", messages[state] || "");
  if (state !== "normal") clearPasswords();
}

document.getElementById("fill-sample").addEventListener("click", () => {
  document.getElementById("account-login-id").value = "practice_1";
  document.getElementById("account-password").value = "Sample-Practice-2026!";
  document.getElementById("account-new-password").value = "Sample-Practice-2027!";
});

document.getElementById("account-form").addEventListener("submit", event => {
  event.preventDefault();
  const selected = document.getElementById("preview-state").value;
  if (selected !== "normal") { renderAccountError(selected); return; }
  const id = document.getElementById("account-login-id").value;
  const password = document.getElementById("account-password").value;
  const newPassword = document.getElementById("account-new-password").value;
  const validPassword = value => { const length = [...value.normalize("NFC")].length; return length >= 8 && length <= 128; };
  if ((["login", "register"].includes(accountMode) && !/^[a-zA-Z0-9_-]{3,50}$/.test(id))
      || !validPassword(password) || (accountMode === "password" && !validPassword(newPassword))) {
    renderAccountError("invalid");
    return;
  }
  clearPasswords();
  if (accountMode === "register") {
    registeredSample = true;
    openAccount("login", accountReturn, accountTrigger, "登録しました。続けてログインしてください。", id.toLowerCase());
  } else if (accountMode === "login") {
    signedIn = true;
    loginId = id.toLowerCase();
    openMypage();
  } else if (accountMode === "password") {
    signedIn = false;
    openAccount("login", "ready", null, "パスワードを変更しました。新しいパスワードでログインしてください。", loginId);
  } else if (accountMode === "delete") {
    signedIn = false;
    loginId = "practice_1";
    registeredSample = true;
    showScreen("ready", true);
    setNotice("ready-notice", "アカウントと保存済みの成績を削除しました。");
  }
});

document.getElementById("account-cancel").addEventListener("click", () => {
  if (accountMode === "register") {
    // 実装の登録取消と同じく、ログインを挟まず設定の開始案内へ戻す。
    showScreen("ready", true);
    return;
  }
  const from = accountReturn;
  const trigger = accountTrigger;
  showScreen(from, true, from === "mypage" && !signedIn ? "unauthorized" : accountReturnState);
  if (trigger?.isConnected && !trigger.closest("[hidden]")) trigger.focus();
  else if (from === "mypage" && !signedIn) document.querySelector("#mypage-feedback button")?.focus();
  else if (from === "mypage" && signedIn) document.getElementById(accountMode === "delete" ? "delete-button" : "password-button").focus();
  else if (from === "ready") document.getElementById("header-account-button").focus();
});
document.getElementById("account-switch").addEventListener("click", () => {
  openAccount("register", accountReturn, accountTrigger);
});

document.querySelectorAll("[data-sort-table]").forEach(button => {
  button.addEventListener("click", () => {
    const table = button.dataset.sortTable;
    const column = Number(button.dataset.sortColumn);
    const previous = tableSorts[table];
    tableSorts[table] = { column, direction: previous.column === column && previous.direction === "ascending" ? "descending" : "ascending" };
    // 文字別表の操作で、取得済みの練習結果や履歴欄の状態を描き直さない。
    renderMypage(document.getElementById("preview-state").value, true);
    button.focus({ preventScroll: true });
    const tableName = table === "alphabet" ? "アルファベット" : "平仮名";
    const columnName = button.querySelector(".sort-label").textContent;
    const directionName = tableSorts[table].direction === "ascending" ? "昇順" : "降順";
    document.getElementById("screen-announcement").textContent = `${tableName}を${columnName}の${directionName}に並べ替えました。`;
  });
});

document.getElementById("header-account-button").addEventListener("click", event => {
  if (signedIn) openMypage();
  else openAccount("login", currentScreen, event.currentTarget);
});
document.getElementById("password-button").addEventListener("click", event => openAccount("password", "mypage", event.currentTarget));
document.getElementById("delete-button").addEventListener("click", event => openAccount("delete", "mypage", event.currentTarget));
document.getElementById("logout-button").addEventListener("click", () => {
  signedIn = false;
  showScreen("ready", true);
  setNotice("ready-notice", "ログアウトしました。");
});

document.querySelectorAll("[data-screen]").forEach(button => {
  button.addEventListener("click", () => {
    const name = button.dataset.screen;
    if (name === "guide") {
      location.hash = "guide";
      return;
    }
    // モックの切替でガイドを閉じた後は、再読み込みでガイドに戻らないようにする。
    if (currentScreen === "guide") history.replaceState(null, "", "#");
    if (name === "mypage") signedIn = true;
    showScreen(name, name === "mypage");
  });
});
document.querySelectorAll("[data-return-ready]").forEach(button => {
  button.addEventListener("click", () => showScreen("ready", true));
});
document.querySelectorAll('input[name="duration"]').forEach(input => {
  input.addEventListener("change", () => { duration = Number(input.value); updateDuration(); });
});
document.getElementById("preview-state").addEventListener("change", () => {
  cancelResultSave();
  pageGeneration += 1;
  const state = document.getElementById("preview-state").value;
  if (currentScreen === "ready" || currentScreen === "finished") signedIn = state !== "guest";
  if (currentScreen === "mypage") signedIn = state !== "unauthorized";
  updateState();
});

function ignoredKey(event) {
  return event.isComposing || event.keyCode === 229 || event.ctrlKey || event.metaKey || event.altKey || event.repeat;
}

document.getElementById("application").addEventListener("keydown", event => {
  if (ignoredKey(event)) return;
  if (event.key === "Escape" && ["countdown", "playing"].includes(currentScreen)) {
    event.preventDefault();
    showScreen("ready", true);
  }
});

document.addEventListener("keydown", event => {
  if (event.key !== " " || !["ready", "finished"].includes(currentScreen)
      || event.defaultPrevented || ignoredKey(event)) return;
  // ページ全体で受け付けつつ、モックの画面切替やサンプル選択の標準操作を優先する。
  const target = event.target;
  if (target instanceof Element
      && (target.closest("button, input, select, a, textarea, summary") || target.matches(":read-write"))) return;
  event.preventDefault();
  showScreen("countdown", true);
});

function showFragment() {
  // 製品の /guide をファイルから開けるモックでも確認できるよう、画面と目次をフラグメントで扱う。
  const target = document.getElementById(location.hash.slice(1));
  if (target?.closest("#screen-guide")) {
    if (currentScreen !== "guide") {
      showScreen("guide", true);
      if (target.id === "guide") window.scrollTo(0, 0);
      else target.scrollIntoView();
    }
    return;
  }
  showScreen(location.hash === "#mypage" ? "mypage" : "ready", true);
  if (location.hash === "#ready") window.scrollTo(0, 0);
}

window.addEventListener("hashchange", showFragment);
renderQuestion();
showFragment();
