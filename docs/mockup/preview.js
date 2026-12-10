"use strict";

// 仕様確認で各状態を何度でも比較できるよう、ゲーム処理を持たない固定表示に限定する。
const previewStates = {
  ready: [["normal", "通常"], ["error", "開始できない場合"]],
  countdown: [["3", "カウント 3"], ["2", "カウント 2"], ["1", "カウント 1"]],
  playing: [["normal", "通常"], ["miss", "ミス表示"], ["ime", "IME 変換中"], ["unfocused", "フォーカスなし"]],
  finished: [["normal", "入力あり"], ["empty", "無入力"]],
};

const screenNames = { ready: "設定", countdown: "カウントダウン", playing: "プレイ", finished: "結果" };
let currentScreen = "ready";
let duration = 120;

// 拗音をコードポイントで分割すると文字数と区切りが仕様とずれるため、出題単位を明示する。
// 「っめ」のガイドは、未入力時に子音重ねを優先する入力仕様に合わせて「mme」とする。
const sampleGroups = [
  [["ぬ", "nu"], ["きゃ", "kya"], ["ほ", "ho"], ["っ", "m"], ["め", "me"]],
  [["ざ", "za"], ["みゅ", "myu"], ["せ", "se"], ["りゃ", "rya"], ["と", "to"]],
  [["へ", "he"], ["びょ", "byo"], ["にゃ", "nya"], ["む", "mu"], ["そ", "so"]],
  [["ぱ", "pa"], ["ちゅ", "chu"], ["ね", "ne"], ["ぎょ", "gyo"], ["わ", "wa"]],
];

function renderQuestion() {
  const groups = document.getElementById("question-groups");
  const kanaRow = document.createElement("div");
  kanaRow.className = "kana-row";
  const romanRow = document.createElement("div");
  romanRow.className = "roman-row";
  sampleGroups.forEach((units, groupIndex) => {
    const kana = document.createElement("span");
    kana.className = "question-group kana-group";
    const roman = document.createElement("span");
    roman.className = "question-group roman-group";
    units.forEach(([letter, spelling], unitIndex) => {
      const kanaUnit = document.createElement("span");
      kanaUnit.textContent = letter;
      if (groupIndex === 0 && unitIndex < 2) kanaUnit.className = "kana-done";
      if (groupIndex === 0 && unitIndex === 2) kanaUnit.className = "kana-active";
      kana.append(kanaUnit);
      const romanUnit = document.createElement("span");
      if (groupIndex === 0 && unitIndex < 2) {
        romanUnit.className = "roman-done";
        romanUnit.textContent = spelling;
      } else if (groupIndex === 0 && unitIndex === 2) {
        const accepted = document.createElement("span");
        accepted.className = "roman-done";
        accepted.textContent = "h";
        const active = document.createElement("span");
        active.className = "roman-active";
        active.textContent = "o";
        romanUnit.append(accepted, active);
      } else {
        romanUnit.textContent = spelling;
      }
      roman.append(romanUnit);
    });
    kanaRow.append(kana);
    romanRow.append(roman);
    // 組の外の半角スペースで区切りと折り返しを表し、アプリと同じ規則で表示する。
    if (groupIndex < sampleGroups.length - 1) {
      kanaRow.append(" ");
      romanRow.append(" ");
    }
  });
  groups.append(kanaRow, romanRow);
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
        : "半角英数で入力してください。区切りのスペースは入力不要です。";
  }
  if (currentScreen === "finished") {
    const empty = selected === "empty";
    document.getElementById("result-kps").textContent = empty ? "0.0" : (360 / duration).toFixed(1);
    document.getElementById("result-accuracy").textContent = empty ? "0.0" : "90.0";
    document.getElementById("result-correct").textContent = empty ? "0" : "360";
    document.getElementById("result-miss").textContent = empty ? "0" : "40";
    document.getElementById("result-completed").textContent = empty ? "0" : "6";
    document.getElementById("accuracy-fill").style.width = empty ? "0%" : "90%";
  }
}

function showScreen(name, moveFocus = false) {
  if (!Object.hasOwn(previewStates, name)) name = "ready";
  currentScreen = name;
  document.querySelectorAll(".screen").forEach(node => { node.hidden = node.id !== `screen-${name}`; });
  document.querySelectorAll("[data-screen]").forEach(button => {
    if (button.dataset.screen === name) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  });
  const stateSelect = document.getElementById("preview-state");
  stateSelect.replaceChildren(...previewStates[name].map(([value, text]) => new Option(text, value)));
  document.getElementById("state-control").hidden = false;
  const hint = document.getElementById("preview-controls-hint");
  hint.hidden = name !== "countdown";
  hint.textContent = "数字は自動で進みません。表示状態から切り替えます。";
  document.getElementById("screen-announcement").textContent = `${screenNames[name]}画面を表示しています。画面モックのため自動進行しません。`;
  updateDuration();
  updateState();
  // タブで見比べる際は操作位置を維持し、アプリ内の操作時だけ仕様のフォーカス先へ移す。
  if (moveFocus) {
    const focusTarget = { ready: "start-prompt", countdown: "countdown-title", playing: "typing-area", finished: "result-title" }[name];
    const target = document.getElementById(focusTarget);
    if (name === "countdown") target.tabIndex = -1;
    target.focus({ preventScroll: true });
  }
}

document.querySelectorAll("[data-screen]").forEach(button => {
  button.addEventListener("click", () => showScreen(button.dataset.screen));
});
document.querySelectorAll("[data-return-ready]").forEach(button => {
  button.addEventListener("click", () => showScreen("ready", true));
});
document.querySelectorAll('input[name="duration"]').forEach(input => {
  input.addEventListener("change", () => { duration = Number(input.value); updateDuration(); });
});
document.getElementById("preview-state").addEventListener("change", updateState);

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

renderQuestion();
showScreen("ready", true);
