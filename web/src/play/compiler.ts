export type Framework = "react" | "solid" | "preact";

export type CompilerStatus = "loading-go" | "loading-solid" | "ready" | "error";

export type BuildRequest = {
  framework: Framework;
  files: Record<string, string>;
};

export type BuildResult = {
  ok: boolean;
  html?: string;
  compiled?: Record<string, string>;
  importMap?: string;
  error?: string;
};

export type CompileOutcome = {
  durationMs: number;
  result: BuildResult;
};

type WorkerMessage =
  | { type: "status"; status: CompilerStatus; error?: string }
  | { type: "result"; id: number; durationMs: number; result: BuildResult };

type PendingResolver = (outcome: CompileOutcome | null) => void;

export type PlaygroundCompiler = {
  compile: (req: BuildRequest) => Promise<CompileOutcome | null>;
  dispose: () => void;
};

export function createPlaygroundCompiler(
  onStatus?: (status: CompilerStatus, error?: string) => void,
): PlaygroundCompiler {
  const worker = new Worker(new URL("./compiler.worker.js", import.meta.url), {
    type: "module",
  });
  let nextId = 1;
  let active: { id: number; resolve: PendingResolver } | null = null;

  worker.onmessage = (event: MessageEvent<WorkerMessage>) => {
    const msg = event.data;
    if (msg.type === "status") {
      onStatus?.(msg.status, msg.error);
      return;
    }
    if (!active || msg.id !== active.id) return;
    const { resolve } = active;
    active = null;
    resolve({ durationMs: msg.durationMs, result: msg.result });
  };

  worker.onerror = (event: ErrorEvent) => {
    const msg = event.message || "Compiler worker failed";
    onStatus?.("error", msg);
    if (active) {
      const { resolve } = active;
      active = null;
      resolve({ durationMs: 0, result: { ok: false, error: msg } });
    }
  };

  return {
    compile(req: BuildRequest): Promise<CompileOutcome | null> {
      const id = nextId++;
      return new Promise((resolve) => {
        if (active) {
          active.resolve(null);
        }
        active = { id, resolve };
        worker.postMessage({ id, req });
      });
    },
    dispose() {
      worker.terminate();
      active?.resolve(null);
      active = null;
    },
  };
}
