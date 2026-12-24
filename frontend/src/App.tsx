import { useState, useRef, useEffect, useLayoutEffect } from "react";
import { createRoot } from "react-dom/client";
import { motion, useReducedMotion } from "motion/react";
import {
  Mic,
  Settings,
  History,
  ArrowUp,
  Square,
  X,
  Eye,
  Check,
  ArrowLeft,
  Minimize2,
  Monitor,
  RotateCcw,
  Pause,
  Play,
} from "lucide-react";
import {
  call,
  send,
  sizes,
  go,
  useIsland,
  type View,
  type Review,
  type Win,
  type Job,
} from "./ipc";
import { AudioWaveform } from "./AudioWaveform";
import "./style.css";

function useSize(view: View, reduced: boolean, panel: boolean) {
  const section = useRef<HTMLElement>(null);
  const previous = useRef<View>(view);
  useLayoutEffect(() => {
    const [width, height, radius] = sizes[view];
    send("size", { width, height, radius, reduced });
    const from = previous.current;
    previous.current = view;
    const el = section.current;
    if (!el) return;
    if (view === "hover" || view === "collapsed") {
      // The native window can reverse mid-flight. Reveal the hint only as
      // space becomes available, without starting a second animation clock.
      const hint = el.querySelector<HTMLElement>(".shortcut")!;
      // Closing a large panel also crosses hover width. Do not flash a
      // shortcut unless the pointer actually entered the compact bar.
      if (view === "collapsed" && from !== "hover") {
        hint.style.opacity = "0";
        return;
      }
      const observer = new ResizeObserver(([entry]) => {
        const t = Math.min(1, Math.max(0, (entry.contentRect.width - 38) / 18));
        hint.style.opacity = String(t * t * (3 - 2 * t));
      });
      observer.observe(hint);
      return () => observer.disconnect();
    }
    if (!panel || reduced) return;
    // Lay out the destination once. Clip it during the native morph instead
    // of rewrapping text and creating scrollbars at every intermediate size.
    el.style.width = width - 2 + "px";
    el.style.height = height - 2 + "px";
    const release = () => {
      el.style.removeProperty("width");
      el.style.removeProperty("height");
    };
    // Restore fluid sizing even if the monitor work area capped the window.
    const timer = window.setTimeout(release, 380);
    return () => {
      window.clearTimeout(timer);
      release();
    };
  }, [view, reduced, panel]);
  return section;
}
function Orb({ view }: { view: View }) {
  const pressed = useRef<[number, number]>([0, 0]);
  return (
    <button
      className={"ai-orb orb-" + (view === "approval" ? "warning" : view)}
      aria-label="Open commands or drag island"
      onPointerDown={(e) => {
        pressed.current = [e.screenX, e.screenY];
        send("drag");
      }}
      onClick={(e) => {
        if (
          ["idle", "hover", "collapsed"].includes(view) &&
          (!e.detail ||
            Math.hypot(
              e.screenX - pressed.current[0],
              e.screenY - pressed.current[1],
            ) < 5)
        )
          go("command");
      }}
    >
      <span className="ai-orb-fluid" />
      <span className="ai-orb-core" />
    </button>
  );
}

function App() {
  const { view, status: s, generation } = useIsland();
  const [low, setLow] = useState(false);
  const reduced = useReducedMotion();
  const light = low || !!reduced;
  const [goal, setGoal] = useState("");
  const [edit, setEdit] = useState("");
  const [error, setError] = useState("");
  const [review, setReview] = useState<Review>();
  const [windows, setWindows] = useState<Win[]>([]);
  const [id, setId] = useState("");
  const [jobs, setJobs] = useState<Job[]>([]);
  const [visionChoice, setVision] = useState<boolean>();
  const vision = !!s?.vision && (visionChoice ?? !!s?.qwen);
  const [follow, setFollow] = useState(false);
  const [remember, setRemember] = useState(true);
  const primary = vision && s?.qwen && s.session && !id;
  const [pause, setPause] = useState(false);
  const [stopPending, setStopping] = useState(false);
  const [draining, setDraining] = useState(false);
  const [queued, setQueued] = useState(false);
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [checking, setChecking] = useState(false);
  const [asking, setAsking] = useState(false);
  const allAccess = {
    mic: true,
    input: true,
    window: true,
    qwen: true,
    pixels: true,
  };
  const [access, setAccess] = useState(allAccess);
  const [custom, setCustom] = useState(false);
  const prompted = useRef(false);
  function applySession(revoke = false) {
    setNotice("");
    void call(
      "access",
      revoke
        ? { session: true }
        : { ...access, session: true, remember, follow },
    )
      .then(() => go("collapsed"))
      .catch((e) => setNotice(e.message));
  }
  const cancel = useRef(0);
  const queue = useRef("");
  const previous = useRef({ active: false, capture: false });
  const action = useRef(false);
  const selected = windows.find((w) => w.id === id);
  const active = !!(
    s?.mic ||
    s?.running ||
    s?.stream?.active ||
    busy ||
    review?.ticket
  );
  const panel = [
    "command",
    "timeline",
    "approval",
    "settings",
    "error",
  ].includes(view);
  const section = useSize(view, light, panel);
  const setup = s?.setup;
  const compact = view === "hover" || view === "collapsed";
  const leaveTimer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(leaveTimer.current), [view]);
  function fail(e: unknown) {
    setError(e instanceof Error ? e.message : String(e));
    go("error");
  }
  function reset() {
    cancel.current++;
    queue.current = "";
    setQueued(false);
    setReview(undefined);
    setPause(false);
    setBusy(false);
    setAsking(false);
    action.current = false;
    setEdit("");
    setVision(undefined);
    setWindows([]);
    setId("");
    setJobs([]);
  }
  async function stop() {
    if (stopPending) return;
    setStopping(true);
    cancel.current++;
    queue.current = "";
    setQueued(false);
    go("executing");
    try {
      await call("stop");
      reset();
      go("collapsed");
    } catch (e) {
      fail(e);
    } finally {
      setStopping(false);
    }
  }
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        void stop();
      }
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  });
  useEffect(() => {
    if (generation) {
      reset();
      if (!stopPending) {
        const waiting = !!s?.draining;
        setDraining(waiting);
        go(waiting ? "executing" : "collapsed");
      }
    }
  }, [generation]);
  useEffect(() => {
    if (!s) return;
    if (s.locked) {
      previous.current = { active: false, capture: false };
      setGoal("");
      reset();
      go("collapsed");
      return;
    }
    if (!prompted.current && s.askSession) {
      prompted.current = true;
      if (
        !s.session &&
        !s.allowMic &&
        !s.input &&
        !s.window &&
        !s.qwen &&
        !s.mic &&
        !s.stream.active &&
        view === "collapsed"
      )
        go("settings");
    }
    if (stopPending) return;
    if (draining) {
      if (!s.draining) {
        setDraining(false);
        go("collapsed");
      }
      return;
    }
    if (
      (previous.current.active || view === "listening") &&
      !s.voice.active &&
      !s.mic
    ) {
      if (s.voice.reply) fail(s.voice.reply);
      else if (view === "listening") go("collapsed");
    }
    if (
      (previous.current.capture || view === "observation") &&
      !s.stream.active
    ) {
      if (s.stream.error) fail(s.stream.error);
      else if (view === "observation") go("collapsed");
    }
    previous.current = { active: s.voice.active, capture: s.stream.active };
    if (["collapsed", "hover"].includes(view)) {
      if (s.mic) go("listening");
      else if (s.stream.active) go("observation");
    }
  }, [s]);
  useEffect(() => {
    if (view === "command" && review?.ticket) {
      go("approval");
      return;
    }
    if (view === "command" || view === "timeline") send("focus");
    else if (
      ["idle", "collapsed", "listening", "executing", "observation"].includes(
        view,
      )
    )
      send("blur");
    if (view === "collapsed") setNotice("");
    if (view === "settings") {
      setFollow(!!s?.follow);
      setRemember(s?.session ? !!s.remembered : true);
      const current = !!(
        s?.session ||
        s?.allowMic ||
        s?.input ||
        s?.window ||
        s?.qwen
      );
      setCustom(
        current && !(s?.allowMic && s.input && s.window && s.qwen && s.vision),
      );
      setAccess(
        !current
          ? allAccess
          : {
              mic: !!s?.allowMic,
              input: !!s?.input,
              window: !!s?.window,
              qwen: !!s?.qwen,
              pixels: !!s?.qwen && !!s?.vision,
            },
      );
    }
    if (view === "timeline") void call("history").then(setJobs).catch(fail);
    if (view === "command" && s?.window)
      void call("windows")
        .then((ws) => setWindows(ws || []))
        .catch(fail);
    if (view === "success") {
      const timer = setTimeout(() => go("collapsed"), 4500);
      return () => clearTimeout(timer);
    }
  }, [view]);
  async function run(
    op: "start" | "advance" | "steer" | "switch" | "ask",
    text = goal,
  ) {
    if (action.current || pause || stopPending) return;
    if (op === "start" && !text.trim()) return;
    if (
      op === "start" &&
      !primary &&
      !s?.input &&
      !/^(help$|what can you do\??$|(?:opendive[, ]+)?(?:is .+ button (?:enabled|disabled|available)|find label |watch (?:the )?export|tell me when (?:the )?export |(?:check )?export status|(?:has|is) the export (?:finished|done)))/i.test(
        text.trim(),
      )
    ) {
      setNotice("Enable app control to run reviewed steps.");
      go("settings");
      return;
    }
    setAsking(op === "ask");
    action.current = true;
    setBusy(true);
    const nonce = cancel.current;
    go(
      op === "advance" || (op === "start" && primary && s?.input)
        ? "executing"
        : "thinking",
    );
    try {
      let result = await call(op, {
        goal: text.trim(),
        id: primary && op === "start" ? "primary" : id,
        vision: op !== "ask" && vision,
        ticket: review?.ticket,
      });
      if (cancel.current !== nonce) return;
      if (queue.current && result.visual && result.ticket) {
        const correction = queue.current;
        queue.current = "";
        setQueued(false);
        result = await call("steer", {
          ticket: result.ticket,
          goal: correction,
        });
        if (cancel.current !== nonce) return;
      }
      queue.current = "";
      setQueued(false);
      setReview(result);
      go(
        op === "ask" || result.detail === "Qwen3-VL · local answer"
          ? "timeline"
          : result.phase === "done"
            ? "success"
            : "approval",
      );
    } catch (e) {
      if (nonce === cancel.current) fail(e);
    } finally {
      if (nonce === cancel.current) {
        action.current = false;
        setBusy(false);
        setAsking(false);
      }
    }
  }
  function voice() {
    if (!s?.allowMic) {
      setNotice("Allow mic access, then tap the mic.");
      go("settings");
      return;
    }
    go("thinking");
    void call("mic")
      .then(() => go("listening"))
      .catch(fail);
  }
  const mic = (
    <button
      className="mic"
      title="Start microphone"
      aria-label="Start microphone"
      onClick={voice}
      onContextMenu={(e) => {
        e.preventDefault();
        go("settings");
      }}
    >
      <Mic size={18} />
    </button>
  );
  const stopBtn = (
    <button
      title="Stop all (Esc)"
      aria-label="Stop all"
      onClick={stop}
      disabled={stopPending}
      className="border border-white/20 rounded-full"
    >
      <Square size={15} fill="currentColor" />
    </button>
  );
  const back = (
    <button
      aria-label="Back"
      onClick={() =>
        go(
          review?.ticket
            ? "approval"
            : busy
              ? "executing"
              : s?.stream?.active
                ? "observation"
                : s?.mic
                  ? "listening"
                  : "command",
        )
      }
    >
      <ArrowLeft size={17} />
    </button>
  );
  const orb = <Orb view={view} />;
  const picker = (
    <select
      aria-label="Target window"
      value={id}
      onChange={(e) => setId(e.target.value)}
    >
      <option value="">
        {vision && s?.qwen && s.session
          ? s.follow
            ? "Desktop · active display"
            : "Desktop · primary"
          : "Choose a window"}
      </option>
      {windows.map((w) => (
        <option key={w.id} value={w.id}>
          {w.title}
        </option>
      ))}
    </select>
  );
  function content() {
    switch (view) {
      case "idle":
        return orb;
      case "collapsed":
      case "hover":
        return (
          <>
            {orb}
            <button
              className="flex-1 whitespace-nowrap"
              title={setup?.label ? setup.detail : undefined}
              onClick={() => go(setup?.label ? "settings" : "command")}
            >
              {setup?.label || "Ask OpenDive"}
            </button>
            <span className="shortcut">
              <kbd>Ctrl Alt T</kbd>
            </span>
            {mic}
          </>
        );
      case "command":
        return (
          <>
            <div className="row">
              {orb}
              <strong className="flex-1">Ask OpenDive</strong>
              {active ? stopBtn : mic}
              <button title="Activity" onClick={() => go("timeline")}>
                <History size={18} />
              </button>
              <button title="Settings" onClick={() => go("settings")}>
                <Settings size={18} />
              </button>
              <button title="Ghost mode" onClick={() => go("idle")}>
                <Minimize2 size={18} />
              </button>
              <button title="Collapse" onClick={() => go("collapsed")}>
                <X size={18} />
              </button>
            </div>
            <textarea
              autoFocus
              placeholder="What would you like me to do?"
              maxLength={6000}
              value={goal}
              onChange={(e) => setGoal(e.target.value)}
              onKeyDown={(e) => {
                if (
                  e.key === "Enter" &&
                  !e.shiftKey &&
                  !e.nativeEvent.isComposing
                ) {
                  e.preventDefault();
                  if (!active) void run("start");
                }
              }}
            />
            <div className="row">
              {s?.qwen && (
                <button
                  className="primary"
                  disabled={active || !goal.trim()}
                  title="Send just this text to local Ollama"
                  onClick={() => run("ask")}
                >
                  Ask Qwen
                </button>
              )}
              {["Open calculator", "Open Notepad", "Help"].map((x) => (
                <button key={x} className="tile" onClick={() => setGoal(x)}>
                  {x}
                </button>
              ))}
            </div>
            <div className="row">
              {s?.window ? (
                picker
              ) : (
                <button onClick={() => go("settings")}>
                  <Monitor size={16} /> Window access
                </button>
              )}
              {selected && (
                <button
                  title="Observe locally"
                  disabled={active}
                  onClick={() =>
                    void call("observe", { id, title: selected.title })
                      .then(() => go("observation"))
                      .catch(fail)
                  }
                >
                  <Eye size={18} />
                </button>
              )}
              {s?.vision && (
                <label>
                  <input
                    type="checkbox"
                    checked={vision}
                    onChange={(e) => setVision(e.target.checked)}
                  />{" "}
                  {s.qwen ? "Qwen vision" : s.provider}
                </label>
              )}
              <small className="ml-auto">
                {s?.paused
                  ? "Access paused"
                  : vision
                    ? s?.qwen
                      ? "Local Ollama"
                      : "Review sharing"
                    : "Local · review first"}
              </small>
              <button
                className="primary"
                disabled={active || !goal.trim() || !s || s.paused}
                onClick={() => run("start")}
              >
                {primary && s?.input ? "Run on desktop" : "Submit"}{" "}
                <ArrowUp size={16} />
              </button>
            </div>
          </>
        );
      case "settings":
        return (
          <>
            <div className="row">
              {back}
              <strong className="flex-1">
                <label>
                  <input
                    type="checkbox"
                    checked={remember}
                    onChange={(e) => setRemember(e.target.checked)}
                  />{" "}
                  Remember access
                </label>
              </strong>
              <label
                className="follow"
                title="Enable spoken desktop tasks and follow the foreground app across displays"
              >
                <input
                  type="checkbox"
                  checked={follow}
                  disabled={!access.window || !access.input}
                  onChange={(e) => setFollow(e.target.checked)}
                />{" "}
                Voice + all displays
              </label>
              <button onClick={() => send("dashboard")}>Advanced</button>
            </div>
            <div className="session-options">
              {custom ? (
                <div className="permission-grid">
                  {(["mic", "input", "window", "qwen", "pixels"] as const).map(
                    (k, i) => (
                      <label key={k}>
                        <input
                          type="checkbox"
                          checked={access[k]}
                          disabled={
                            k === "pixels" && (!access.qwen || !access.window)
                          }
                          onChange={(e) => {
                            const next = { ...access, [k]: e.target.checked };
                            if (!next.qwen || !next.window) next.pixels = false;
                            setAccess(next);
                          }}
                        />
                        {
                          [
                            "Mic",
                            "App control",
                            "Capture window",
                            "Local Qwen",
                            "Share frames",
                          ][i]
                        }
                      </label>
                    ),
                  )}
                  <button
                    onClick={() => {
                      setAccess(allAccess);
                      setCustom(false);
                    }}
                  >
                    Select all
                  </button>
                </div>
              ) : (
                <>
                  <div className="row">
                    <strong>Mic, app control & local Qwen</strong>
                    <button onClick={() => setCustom(true)}>Customize</button>
                  </div>
                  <p>
                    Voice and desktop tasks can act immediately. Local Qwen sees
                    the masked active display when following. Esc stops control.
                  </p>
                </>
              )}
            </div>
            <div className="row session-audio">
              <span title="Prefers a headset microphone, then Windows default">
                <Mic size={15} /> Auto mic
              </span>
              <small>
                {s?.whisper ? "Whisper · English" : "Windows speech"}
              </small>
              <label>
                <input
                  type="checkbox"
                  checked={low}
                  onChange={(e) => setLow(e.target.checked)}
                />
                Low power
              </label>
            </div>
            <div className="row">
              <small className="flex-1" role="status">
                {notice || setup?.detail || "Headset or Windows default"}
              </small>
              <button
                className="tile ml-auto"
                disabled={checking}
                onClick={() => {
                  if (setup?.running || setup?.retry) {
                    setNotice("");
                    void call(
                      setup.running ? "pauseSetup" : "retrySetup",
                    ).catch((e) => setNotice(e.message));
                    return;
                  }
                  setChecking(true);
                  void call("checkQwen")
                    .then(() => setNotice("Qwen3-VL 2B installed in Ollama."))
                    .catch((e) => setNotice(e.message))
                    .finally(() => setChecking(false));
                }}
              >
                {setup?.running
                  ? "Pause setup"
                  : setup?.retry
                    ? "Retry setup"
                    : checking
                      ? "Checking…"
                      : "Check model"}
              </button>
            </div>
            <div className="row">
              {s?.session || s?.paused ? (
                <button className="revoke" onClick={() => applySession(true)}>
                  Revoke access
                </button>
              ) : (
                <button onClick={() => go("collapsed")}>Not now</button>
              )}
              {active ? (
                stopBtn
              ) : (
                <button className="primary" onClick={() => applySession()}>
                  {s?.session
                    ? "Save changes"
                    : Object.values(access).some(Boolean)
                      ? remember
                        ? "Allow & remember"
                        : "Allow until quit"
                      : "Disable access"}
                </button>
              )}
            </div>
          </>
        );
      case "listening":
        return (
          <>
            {orb}
            {s?.voice?.phase === "Starting" ? (
              <small className="flex-1">Starting mic…</small>
            ) : s?.voice?.reply ? (
              <button
                className="truncate flex-1"
                onClick={() => go("timeline")}
              >
                <span className="truncate">{s.voice.reply}</span>
              </button>
            ) : (
              <AudioWaveform peak={s?.peak || 0} />
            )}
            {s?.voice?.vendor && s.voice.vendor !== "offline" && (
              <small>{s.qwen ? "Qwen" : s.voice.vendor}</small>
            )}
            {stopBtn}
          </>
        );
      case "thinking":
      case "executing":
        return (
          <>
            {orb}
            <button
              className="flex-1 truncate"
              disabled={stopPending || draining || (busy && primary)}
              onClick={() => go("timeline")}
            >
              {stopPending || draining
                ? "Stopping…"
                : busy
                  ? view === "thinking"
                    ? asking
                      ? "Asking Qwen…"
                      : "Preparing review…"
                    : "Running desktop task…"
                  : "Starting microphone…"}
            </button>
            {stopBtn}
          </>
        );
      case "observation":
        return (
          <>
            <Eye color="#35d9ff" />
            <button className="flex-1 min-w-0" onClick={() => go("timeline")}>
              <span className="truncate">
                {s?.watch ? "AI watching" : "Local capture"} ·{" "}
                {s?.stream?.title}
              </span>
            </button>
            <small>
              {s?.stream?.changed}{" "}
              {s?.stream?.changed === 1 ? "change" : "changes"}
            </small>
            {stopBtn}
          </>
        );
      case "approval":
        return (
          <>
            <div className="row">
              {orb}
              <strong className="flex-1">
                {pause
                  ? "Review paused"
                  : review?.phase === "share"
                    ? "Review before sharing"
                    : "Approval required"}
              </strong>
              <small>Step {review?.round}</small>
              {stopBtn}
            </div>
            <div className="overflow-auto">
              <p>{review?.label}</p>
              <small>{review?.detail}</small>
            </div>
            <div className="row">
              <button onClick={() => setPause(!pause)}>
                {pause ? <Play size={15} /> : <Pause size={15} />}
                {pause ? "Resume" : "Pause"}
              </button>
              <button onClick={() => go("timeline")}>Details</button>
              <button
                className="primary ml-auto"
                disabled={pause || (!s?.input && review?.phase !== "share")}
                onClick={() =>
                  review?.image ? go("timeline") : run("advance")
                }
              >
                {review?.image
                  ? "Review frame"
                  : s?.input
                    ? "Approve step"
                    : "App control off"}
              </button>
            </div>
          </>
        );
      case "timeline":
        return (
          <>
            <div className="row">
              {back}
              <strong className="flex-1">Activity</strong>
              {active && stopBtn}
            </div>
            <div className="overflow-auto flex-1 space-y-3">
              {review && (
                <>
                  <p>
                    {review.label} · {review.detail}
                  </p>
                  {review.point && (
                    <p>
                      Point ({review.point.x}, {review.point.y})
                    </p>
                  )}
                  {review.image && (
                    <img alt="Window for this step" src={review.image} />
                  )}
                </>
              )}
              {s?.voice?.reply && <p>{s.voice.reply}</p>}
              {s?.stream?.active && (
                <div>
                  <p>
                    {s.stream.title} · {s.stream.changed}{" "}
                    {s.stream.changed === 1 ? "change" : "changes"}
                  </p>
                  <p>{s.watchError || s.watchResult}</p>
                  {s.watch ? (
                    <button
                      className="tile"
                      onClick={() => void call("unwatch").catch(fail)}
                    >
                      Stop AI sharing
                    </button>
                  ) : (
                    s.vision && (
                      <>
                        <input
                          className="w-full"
                          placeholder="What should the model look for?"
                          value={edit}
                          onChange={(e) => setEdit(e.target.value)}
                        />
                        <button
                          className="tile"
                          disabled={!edit.trim()}
                          onClick={() =>
                            void call("watch", {
                              id: s.stream.id,
                              goal: edit,
                              title: s.provider,
                            }).catch(fail)
                          }
                        >
                          Send changed frames and question to {s.provider} every
                          5s · up to 60
                        </button>
                      </>
                    )
                  )}
                </div>
              )}
              {jobs.length === 0 && !review && (
                <small>No reviewed tasks yet</small>
              )}
              {jobs.map((j) => (
                <div key={j.id}>
                  <small>{j.state}</small>
                  {!active && j.goal !== "Type text (hidden)" && (
                    <button
                      className="ml-2"
                      title="Load for review"
                      onClick={() => {
                        setGoal(j.goal);
                        setVision(undefined);
                        go("command");
                      }}
                    >
                      <RotateCcw size={14} />
                      Use again
                    </button>
                  )}
                  <p>
                    {j.goal} · {j.result}
                  </p>
                </div>
              ))}
            </div>
            {review?.image && (
              <button
                disabled={
                  pause || busy || (review.phase !== "share" && !s?.input)
                }
                className="primary"
                onClick={() => run("advance")}
              >
                {review.phase === "share"
                  ? "Send reviewed frame"
                  : "Approve step"}
              </button>
            )}
            {vision && (busy || review?.ticket) && (
              <>
                <div className="row">
                  <input
                    placeholder={
                      queued
                        ? "Correction queued for next review"
                        : "Correct the next step"
                    }
                    value={edit}
                    onChange={(e) => setEdit(e.target.value)}
                  />
                  <button
                    disabled={!edit.trim() || pause}
                    onClick={() => {
                      if (busy) {
                        queue.current = edit;
                        setQueued(true);
                        setEdit("");
                      } else void run("steer", edit);
                    }}
                  >
                    {busy ? "Queue" : "Steer"}
                  </button>
                </div>
                {!busy && (
                  <div className="row">
                    {picker}
                    <button
                      disabled={!id || pause}
                      onClick={() => run("switch")}
                    >
                      Change target
                    </button>
                  </div>
                )}
              </>
            )}
          </>
        );
      case "success":
        return (
          <>
            {orb}
            <Check size={17} />
            <button className="flex-1 min-w-0" onClick={() => go("timeline")}>
              <span className="truncate">{review?.label}</span>
            </button>
            {review?.detail !== "Qwen3-VL · local answer" &&
              !review?.visual &&
              /^type /i.test(goal) &&
              selected && (
                <button
                  title="Review Ctrl+Z in the same window"
                  onClick={() => {
                    setGoal("press ctrl+z");
                    setVision(undefined);
                    go("command");
                  }}
                >
                  Undo…
                </button>
              )}
            <button title="View result" onClick={() => go("timeline")}>
              <History size={16} />
            </button>
          </>
        );
      case "error":
        return (
          <>
            <div className="row">
              {orb}
              <p className="flex-1 overflow-auto max-h-14">{error}</p>
              {stopBtn}
              <button title="Review request" onClick={() => go("command")}>
                <RotateCcw size={17} />
              </button>
            </div>
          </>
        );
    }
  }
  return (
    <main
      className={"opendive-glass state-" + view + (light ? " light" : "")}
      style={{ borderRadius: compact ? 999 : sizes[view][2] }}
      onPointerEnter={() => {
        window.clearTimeout(leaveTimer.current);
        if (view === "collapsed") go("hover");
      }}
      onPointerLeave={() => {
        if (view === "hover") {
          window.clearTimeout(leaveTimer.current);
          leaveTimer.current = window.setTimeout(() => {
            if (useIsland.getState().view === "hover") go("collapsed");
          }, 65);
        }
      }}
      onDragOver={(e) => e.preventDefault()}
      onDrop={async (e) => {
        e.preventDefault();
        const f = e.dataTransfer.files[0];
        if (!f || active) return;
        if (f.size > 5500 || !/[.](txt|md|csv|json)$/i.test(f.name)) {
          fail("Drop a text file under 5.5 KB to review it.");
          return;
        }
        const stamp = cancel.current;
        const text = await f.text();
        if (
          stamp !== cancel.current ||
          useIsland.getState().status?.locked ||
          action.current
        )
          return;
        setGoal(text);
        go("command");
      }}
    >
      <div className="privacy">
        {s?.mic && <i title="Microphone active" className="bg-cyan-300" />}
        {s?.stream?.active && (
          <i title="Window capture active" className="bg-amber-300" />
        )}
        {s?.watch && <i title="AI sharing" className="bg-red-400" />}
      </div>
      <motion.section
        ref={section}
        key={compact ? "compact" : view}
        className={panel ? "panel" : ""}
        initial={light || compact ? false : { opacity: 0, y: panel ? 4 : 0 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{
          duration: light ? 0 : 0.17,
          delay: panel && !light ? 0.13 : 0,
          ease: "easeOut",
        }}
      >
        {content()}
      </motion.section>
    </main>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
send("ready");
