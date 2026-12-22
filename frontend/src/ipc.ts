import { create } from "zustand";
export const sizes = {
  idle: [48, 48, 24],
  collapsed: [180, 44, 22],
  hover: [240, 48, 24],
  command: [620, 316, 24],
  listening: [360, 56, 28],
  thinking: [300, 48, 24],
  executing: [420, 56, 28],
  timeline: [620, 420, 24],
  observation: [440, 56, 28],
  approval: [460, 180, 24],
  success: [320, 56, 28],
  error: [420, 100, 20],
  settings: [460, 256, 24],
} as const;
export type View = keyof typeof sizes;
export type Review = {
  phase: string;
  ticket?: string;
  label: string;
  detail: string;
  image?: string;
  round: number;
  visual: boolean;
  point?: { x: number; y: number };
};
export type Win = { id: string; title: string; app: string };
export type Job = { goal: string; result: string; state: string; id: string };
export type Status = {
  follow?: boolean;
  setup?: { label: string; detail: string; running: boolean; retry: boolean };
  askSession?: boolean;
  session?: boolean;
  remembered?: boolean;
  epoch: number;
  locked: boolean;
  paused: boolean;
  mic: boolean;
  peak: number;
  window: boolean;
  input: boolean;
  allowMic: boolean;
  qwen: boolean;
  whisper: boolean;
  busy: boolean;
  draining: boolean;
  running: boolean;
  vision: boolean;
  provider: string;
  watch: boolean;
  watchResult: string;
  watchError: string;
  voice: { active: boolean; phase: string; reply: string; vendor: string };
  stream: {
    id: string;
    active: boolean;
    title: string;
    changed: number;
    error: string;
  };
};
type Result = {
  retrySetup: null;
  pauseSetup: null;
  checkQwen: null;
  ask: Review;
  start: Review;
  advance: Review;
  steer: Review;
  switch: Review;
  windows: Win[];
  history: Job[];
  access: null;
  mic: null;
  observe: null;
  watch: null;
  unwatch: null;
  stop: null;
};
type Event = {
  status?: Status;
  seq?: number;
  epoch?: number;
  value?: unknown;
  error?: string;
  open?: boolean;
  device?: string;
};
declare global {
  interface Window {
    chrome: { webview: { postMessage: (s: string) => void } };
    islandReceive: (data: Event) => void;
  }
}
const key = document.currentScript?.nonce;
let seq = 0;
const pending = new Map<
  number,
  { resolve: (x: any) => void; reject: (e: Error) => void }
>();
export const useIsland = create<{
  status?: Status;
  view: View;
  device: string;
  generation: number;
}>(() => ({ view: "collapsed", device: "", generation: 0 }));
export function go(view: View) {
  useIsland.setState({ view });
}
export function send(
  op:
    | keyof Result
    | "ready"
    | "drag"
    | "blur"
    | "focus"
    | "size"
    | "dashboard"
    | "device",
  body: Record<string, unknown> = {},
) {
  window.chrome.webview.postMessage(
    JSON.stringify({
      ...body,
      op,
      key,
      epoch: useIsland.getState().status?.epoch ?? 0,
    }),
  );
}
export function call<T extends keyof Result>(
  op: T,
  body: Record<string, unknown> = {},
): Promise<Result[T]> {
  const id = ++seq;
  return new Promise((resolve, reject) => {
    const timer = setTimeout(
      () => {
        pending.delete(id);
        reject(new Error("No confirmation from Windows. Press Esc to stop."));
      },
      op === "stop" ? 12000 : 98000,
    );
    pending.set(id, {
      resolve: (x) => {
        clearTimeout(timer);
        resolve(x);
      },
      reject: (e) => {
        clearTimeout(timer);
        reject(e);
      },
    });
    send(op, { ...body, seq: id });
  });
}
window.islandReceive = (e) => {
  const st = useIsland.getState();
  if (e.status) {
    const status = e.status;
    if (st.status && status.epoch < st.status.epoch) return;
    if (st.status && status.epoch !== st.status.epoch) {
      useIsland.setState({ generation: st.generation + 1 });
    }
    useIsland.setState({ status });
  }
  if (e.open) go("command");
  if (e.device) useIsland.setState({ device: e.device });
  if (e.seq) {
    const cb = pending.get(e.seq);
    pending.delete(e.seq);
    if (e.error) cb?.reject(new Error(e.error));
    else cb?.resolve(e.value);
  }
};
