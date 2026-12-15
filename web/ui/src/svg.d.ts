declare module "*.svg" { const text: string; export default text; }
declare module "*.md" { const text: string; export default text; }
declare module "*.css";
/** Made by web/build from the files in the folder "languages": what loads each, and how much of it is done, in percent. */
declare module "languages" { export const load: Record<string, () => Promise<{ default: Record<string, string> }>>; export const speech: Record<string, () => Promise<{ default: Record<string, string> }>>; export const done: Record<string, number>; }
