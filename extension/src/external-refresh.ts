// Refresh triggers for source roots outside the workspace folders. VS Code's
// file watcher can miss events, and those roots depend on it alone. The owner
// re-checks their closed files when the window regains focus or when a file
// inside such a root is saved, and at no other time.

export interface Disposable {
  dispose(): unknown;
}
export interface WindowFocusState {
  readonly focused: boolean;
}
export interface WindowFocus {
  /** The current window state, read when the owner starts. */
  readonly state: WindowFocusState;
  onDidChangeWindowState(
    listener: (state: WindowFocusState) => unknown,
  ): Disposable;
}
/**
 * Sweeps the requested roots, or every root when `roots` is undefined. The
 * signal aborts when the owner is disposed.
 */
export type ExternalRootSweep<Key> = (
  roots: ReadonlySet<Key> | undefined,
  signal: AbortSignal,
) => Promise<void>;

// One sweep runs at a time. Requests made while it runs merge into a single
// follow-up sweep, so a burst of focus changes or saves never overlaps sweeps
// and never queues more than one more.
export class ExternalRootRefresh<Key> implements Disposable {
  private readonly controller = new AbortController();
  private readonly listener: Disposable;
  private focused: boolean;
  private running?: Promise<void>;
  // undefined: nothing pending; "all": every root; a set: those roots.
  private pending?: Set<Key> | "all";
  private disposed = false;
  private readonly sweep: ExternalRootSweep<Key>;
  // Receives each sweep so its owner can join it and report its failure.
  private readonly admit: (work: Promise<void>) => void;

  constructor(
    window: WindowFocus,
    sweep: ExternalRootSweep<Key>,
    admit: (work: Promise<void>) => void,
  ) {
    this.sweep = sweep;
    this.admit = admit;
    this.focused = window.state.focused;
    this.listener = window.onDidChangeWindowState((state) => {
      const gained = !this.focused && state.focused;
      this.focused = state.focused;
      if (gained) this.request();
    });
  }
  /** A file inside the external root `root` was saved. */
  saved(root: Key): void {
    this.request([root]);
  }
  private request(roots?: Iterable<Key>): void {
    if (this.disposed) return;
    if (!roots || this.pending === "all") this.pending = "all";
    else this.pending = new Set([...(this.pending ?? []), ...roots]);
    if (!this.running) this.start();
  }
  private start(): void {
    const requested = this.pending;
    this.pending = undefined;
    const roots = requested === "all" ? undefined : requested;
    const work = Promise.resolve()
      .then(() => this.sweep(roots, this.controller.signal))
      .finally(() => {
        this.running = undefined;
        if (this.pending && !this.disposed) this.start();
      });
    this.running = work;
    this.admit(work);
  }
  /** Resolves when no sweep runs, including follow-ups admitted meanwhile. */
  async join(): Promise<void> {
    while (this.running) await this.running.catch(() => undefined);
  }
  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.pending = undefined;
    this.controller.abort();
    this.listener.dispose();
  }
}
