// A single short confirmation at the bottom of the screen, e.g. after
// adding songs to the queue. A new message replaces the current one.
class Toast {
  message = $state("");
  private timer: ReturnType<typeof setTimeout> | undefined;

  private held = false;

  /** Like `show`, and what the same failure shows right after it doesn't replace the message. */
  insist(message: string) {
    this.show(message);
    this.held = true;
    setTimeout(() => (this.held = false), 0);
  }

  show(message: string) {
    if (this.held) return;
    this.message = message;
    clearTimeout(this.timer);
    this.timer = setTimeout(() => (this.message = ""), 2600);
  }
}

export const toast = new Toast();
