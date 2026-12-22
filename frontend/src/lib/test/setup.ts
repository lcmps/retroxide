// What jsdom lacks and the bits-ui controls call: menus scroll their highlighted item into
// view and capture the pointer while it is pressed.
const element = Element.prototype as Element & Record<string, unknown>;
element.scrollIntoView ??= () => {};
element.hasPointerCapture ??= () => false;
element.setPointerCapture ??= () => {};
element.releasePointerCapture ??= () => {};
