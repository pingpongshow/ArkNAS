declare module "@novnc/novnc" {
  export default class RFB extends EventTarget {
    constructor(target: HTMLElement, url: string, options?: { shared?: boolean; credentials?: { password?: string }; wsProtocols?: string[] });
    scaleViewport: boolean; focusOnClick: boolean; background: string;
    disconnect(): void; focus(): void; sendCtrlAltDel(): void; clipboardPasteFrom(text: string): void; sendCredentials(c: { password: string }): void;
  }
}
