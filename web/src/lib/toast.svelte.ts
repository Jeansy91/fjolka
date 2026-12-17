// A single short confirmation at the bottom of the screen, e.g. after
// adding songs to the queue. A new message replaces the current one.
class Toast {
  message = $state("");
  private timer: ReturnType<typeof setTimeout> | undefined;

  show(message: string) {
    this.message = message;
    clearTimeout(this.timer);
    this.timer = setTimeout(() => (this.message = ""), 2600);
  }
}

export const toast = new Toast();
