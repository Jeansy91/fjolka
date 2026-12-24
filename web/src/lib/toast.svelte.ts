// A single short confirmation at the bottom of the screen, e.g. after
// adding songs to the queue. A new message replaces the current one.
export interface ToastAction {
  label: string;
  run: () => void;
}

// With something to press there is more time, and none runs while it has the pointer or the focus.
const PLAIN_MS = 2600;
const ACTION_MS = 8000;

class Toast {
  message = $state("");
  action = $state.raw<ToastAction | undefined>(undefined);
  private timer: ReturnType<typeof setTimeout> | undefined;
  private held = false;

  /** Like `show`, and what the same failure shows right after it doesn't replace the message. */
  insist(message: string) {
    this.show(message);
    this.held = true;
    setTimeout(() => (this.held = false), 0);
  }

  show(message: string, action?: ToastAction) {
    if (this.held) return;
    this.message = message;
    this.action = action;
    this.resume();
  }

  hold() {
    clearTimeout(this.timer);
  }

  resume() {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.close(), this.action ? ACTION_MS : PLAIN_MS);
  }

  act() {
    const action = this.action;
    this.close();
    action?.run();
  }

  private close() {
    clearTimeout(this.timer);
    this.message = "";
    this.action = undefined;
  }
}

export const toast = new Toast();
