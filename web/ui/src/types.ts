// Made by web/build from the API. Don't change it by hand.

export interface AboutBIOS {
  date?: string;
  maker?: string;
  version?: string;
}

export interface AboutBoard {
  maker?: string;
  model?: string;
  serial?: string;
  version?: string;
}

export interface AboutCPU {
  aes?: boolean;
  base_mhz?: number;
  caches: AboutCache[];
  cores: number;
  model?: string;
  most_mhz?: number;
  small_cores?: number;
  strong_cores?: number;
  threads: number;
}

export interface AboutCache {
  bytes: number;
  kind?: string;
  level: number;
}

export interface AboutCard {
  bond?: string;
  mbit?: number;
  mtu: number;
  name: string;
  of?: string[];
  up: boolean;
}

export interface AboutInfo {
  bios: AboutBIOS;
  board: AboutBoard;
  cpu: AboutCPU;
  iommu: boolean;
  kernel: string;
  maker?: string;
  memory: AboutMemory;
  model?: string;
  networks: AboutCard[];
  openssl?: string;
  virtual: boolean;
}

export interface AboutMemory {
  bytes: number;
  ecc?: boolean;
  free_slots?: string[];
  kind?: string;
  modules: AboutModule[];
  most_bytes?: number;
  slots?: number;
}

export interface AboutModule {
  bytes: number;
  kind?: string;
  maker?: string;
  part?: string;
  rated_speed?: number;
  slot?: string;
  speed?: number;
}

export interface Accepted {
  task?: TaskTask;
}

export interface AccessSession {
  began: string;
  from: string;
  id: string;
  seen: string;
  this: boolean;
  user: string;
  with: string;
}

export interface AccessToken {
  can: string[];
  created: string;
  description?: string;
  expires: string;
  from?: string;
  id: string;
  name: string;
  used?: string;
  user: string;
}

export interface Address {
  address: string;
}

export interface Alert {
  do: string;
  drive?: string;
  level: string;
  name?: string;
  since: string;
  text: string;
  what: string;
}

export interface Allowed {
  shares: Record<string, string>;
}

export interface AppSeen {
  app: DockerApp;
  notes: string[];
  risks: string[];
}

export interface AppSet {
  app: DockerApp;
  like?: string;
  was?: string;
}

export interface AppsaveBackup {
  bytes: number;
  files?: number;
  id: string;
  made: string;
  notes?: string[];
  parts: AppsavePart[];
  server?: string;
  units: AppsaveSaved[];
  version: number;
  written: number;
}

export interface AppsaveFolderSeen {
  bytes?: number;
  in: boolean;
  own: boolean;
  path: string;
  why?: string;
}

export interface AppsaveLast {
  began: string;
  ended?: string;
  error?: string;
  id?: string;
  notes?: string[];
  plan?: boolean;
}

export interface AppsavePart {
  bytes: number;
  file: string;
  path: string;
  sha256?: string;
  written?: number;
}

export interface AppsaveSaved {
  files?: Record<string, string>;
  name: string;
  parts: number[];
  title: string;
}

export interface AppsaveSettings {
  also?: string[];
  from: string;
  keep: number;
  leave?: string[];
  on: boolean;
  run?: string[];
  server: boolean;
  share: string;
  skip?: string[];
  to: string;
  when: string;
}

export interface AppsaveUnitSeen {
  folders: AppsaveFolderSeen[];
  group: boolean;
  in: boolean;
  name: string;
  stops: boolean;
  title: string;
  volumes: number;
}

export interface AppsaveView {
  backups: AppsaveBackup[];
  last?: AppsaveLast;
  next?: string;
  settings: AppsaveSettings;
  units: AppsaveUnitSeen[];
  units_why?: string;
  why?: string;
}

export interface AppsaveWish {
  by?: string;
  id: string;
  unit: string;
}

export interface AppstoreAsk {
  help?: string;
  kind: string;
  name: string;
  optional?: boolean;
  title: string;
}

export interface AppstoreGPUChoice {
  image?: string;
  needs: boolean;
  options: AppstoreGPUOption[];
}

export interface AppstoreGPUOption {
  card: string;
  compute?: boolean;
  containers?: Record<string, DockerGPUPart>;
  have: boolean;
  image?: string;
  note?: string;
  ready: boolean;
  values?: Record<string, string>;
}

export interface AppstoreHomeAt {
  address?: string;
  network?: string;
  reach: boolean;
  subnet?: string;
}

export interface AppstoreItem {
  about: string;
  docs?: string;
  finish?: string;
  good?: boolean;
  group: boolean;
  have: boolean;
  help?: string;
  id: string;
  image?: string;
  kind: string;
  licence?: string;
  list: string;
  maker?: string;
  name: string;
  needs?: string[];
  note?: string;
  packer?: string;
  page?: string;
  recipe: string;
  show?: string[];
  source?: string;
  title: string;
}

export interface AppstoreReady {
  about: string;
  app?: DockerApp;
  asks: AppstoreAsk[];
  docs?: string;
  finish?: string;
  good?: boolean;
  gpus?: AppstoreGPUChoice;
  group: boolean;
  have: boolean;
  help?: string;
  home?: AppstoreHomeAt;
  id: string;
  image?: string;
  kind: string;
  licence?: string;
  list: string;
  maker?: string;
  name: string;
  needs?: string[];
  note?: string;
  packer?: string;
  page?: string;
  recipe: string;
  show?: string[];
  source?: string;
  stack?: DockerStack;
  taken: DockerLookPort[];
  title: string;
}

export interface AppstoreSource {
  address: string;
  id: string;
  off: boolean;
  title: string;
}

export interface AppstoreSourceSeen {
  address: string;
  apps: number;
  here: boolean;
  id: string;
  looked?: string;
  newer: string[];
  off: boolean;
  plugins: number;
  skipped: string[];
  title: string;
  usual: boolean;
  when?: string;
  wrong?: string;
}

export interface AppstoreView {
  appdata: string;
  apps: AppstoreItem[];
  counts: Record<string, number>;
  kinds: string[];
  lists: Record<string, string>;
  share: boolean;
  total: number;
}

export interface Args {
  by?: string;
  correct?: boolean;
  discard?: boolean;
  disk?: string;
  erase?: string;
  from?: string;
  fs?: string;
  lose?: string[];
  places?: Place[];
  slot?: string;
  test?: string;
  trust?: boolean;
}

export interface Arranged {
  order: number;
  start: boolean;
  wait_seconds: number;
}

export interface Array {
  alerts: Alert[];
  busy: boolean;
  commands: string[];
  error?: string;
  interrupted?: string;
  jobs: Work[];
  last_check?: Check;
  notices: Notice[];
  recovery?: Recovery;
  schedule: Schedule;
  slots: Slot[];
  state: string;
  stick_problem?: string;
  unclean?: boolean;
  work?: Work;
}

export interface Aside {
  back?: boolean;
  ids: number[];
}

export interface Ask {
  by?: string;
  command: string;
  correct?: boolean;
  degraded?: boolean;
  discard?: boolean;
  disk?: string;
  drives?: string[];
  erase?: string;
  erase_drives?: string[];
  force?: boolean;
  from?: string;
  fs?: string;
  key?: string;
  key_file?: string;
  lose?: string[];
  new_key?: string;
  new_key_file?: string;
  old?: string;
  places?: Place[];
  pool?: string;
  profile?: string;
  slot?: string;
  test?: string;
  trust?: boolean;
}

export interface AskHelper {
  url: string;
}

export interface Assistant {
  offer: boolean;
  steps: AssistantStep[];
}

export interface AssistantNote {
  away?: boolean;
  left?: string;
  seen?: string;
}

export interface AssistantStep {
  key: string;
  state: string;
}

export interface BackupAddress {
  address: string;
}

export interface BackupAsks {
  at: string;
  text: string;
  version?: string;
}

export interface BackupCloudAccess {
  has: string[];
  key?: boolean;
  signed_in?: boolean;
  values: Record<string, string>;
}

export interface BackupCloudChoice {
  label: string;
  value: string;
}

export interface BackupCloudField {
  choices?: BackupCloudChoice[];
  example?: string;
  help?: string;
  kind: string;
  label: string;
  more?: boolean;
  name: string;
  needed?: boolean;
}

export interface BackupCloudKind {
  fields: BackupCloudField[];
  help: string;
  id: string;
  name: string;
  path: string;
  sign_in?: boolean;
}

export interface BackupCloudSeen {
  fingerprint?: string;
  folders: string[];
  free_bytes?: number;
  known?: string;
  missing?: boolean;
  ok: boolean;
  our_key?: string;
  size_bytes?: number;
  why?: string;
}

export interface BackupCloudSignIn {
  id: string;
  url: string;
}

export interface BackupCloudTry {
  place: BackupPlace;
  values: Record<string, string>;
}

export interface BackupCover {
  jobs: string[];
  last?: string;
  off?: boolean;
  part?: boolean;
}

export interface BackupDrive {
  bytes?: number;
  encrypted?: boolean;
  name?: string;
  serial: string;
}

export interface BackupErase {
  encrypt?: boolean;
  label: string;
  model: string;
  serial: string;
}

export interface BackupFinds {
  files: BackupFound[];
  more?: boolean;
}

export interface BackupFound {
  drive?: string;
  in: string[];
  path: string;
}

export interface BackupHours {
  from: number;
  to: number;
}

export interface BackupInternet {
  budget_bytes: number;
  day: number;
  free?: BackupHours[];
  hours?: BackupHours[];
  on: boolean;
  speed_bytes: number;
}

export interface BackupItem {
  bytes?: number;
  kind: string;
  name: string;
  time?: string;
}

export interface BackupItems {
  items: BackupItem[];
  more?: number;
  path: string;
}

export interface BackupJob {
  folder?: string;
  id: string;
  keep: KeepRule;
  make_room?: boolean;
  name: string;
  on: boolean;
  place: string;
  proof?: string;
  rank?: number;
  set: string;
  taken_over?: boolean;
  when?: string;
  when_connected?: boolean;
}

export interface BackupJobSeen {
  doing?: string;
  folder?: string;
  id: string;
  its_folder: string;
  keep: KeepRule;
  kept: BackupKept;
  make_room?: boolean;
  name: string;
  next?: string;
  now?: BackupNow;
  on: boolean;
  place: string;
  place_name: string;
  proof?: string;
  rank?: number;
  set: string;
  set_name: string;
  taken_over?: boolean;
  when?: string;
  when_connected?: boolean;
}

export interface BackupKept {
  again?: string;
  asks?: BackupAsks;
  at?: string;
  drives?: Record<string, string>;
  good?: string;
  last?: BackupRun;
  pending?: string;
  proof?: BackupProven;
  proof_at?: string;
  redo?: boolean;
  seeded?: string;
  since?: string;
  sure?: boolean;
  told?: string;
  tried?: boolean;
  tries?: number;
  turn?: number;
  waits?: string;
  wants_proof?: boolean;
}

export interface BackupKey {
  key: string;
  serial: string;
}

export interface BackupKeys {
  keys: Record<string, string>;
}

export interface BackupMade {
  id: string;
}

export interface BackupMeter {
  from: string;
  sent_bytes: number;
}

export interface BackupNow {
  began: string;
  bytes: number;
  copied_bytes: number;
  drive?: string;
  file?: string;
  files: number;
  of_bytes?: number;
  phase: string;
}

export interface BackupOffer {
  here: boolean;
  jobs: BackupJob[];
  notes: string[];
  places: BackupPlace[];
  rules: BackupRules;
  sets: BackupSet[];
}

export interface BackupOnDrive {
  bytes?: number;
  encrypted?: boolean;
  here: boolean;
  last?: string;
  name?: string;
  planned_bytes: number;
  serial: string;
  units: string[];
}

export interface BackupOwn {
  own_password: string;
}

export interface BackupPaths {
  paths: string[];
}

export interface BackupPlace {
  cloud?: string;
  compress?: boolean;
  drives?: BackupDrive[];
  encrypt?: boolean;
  folder?: string;
  host?: string;
  id: string;
  internet?: boolean;
  key_saved?: boolean;
  kind: string;
  known?: string;
  name: string;
  path?: string;
  port?: number;
  user?: string;
}

export interface BackupPlaceSeen {
  cloud?: string;
  compress?: boolean;
  drives?: BackupDrive[];
  encrypt?: boolean;
  folder?: string;
  free_bytes?: number;
  has_secret?: boolean;
  here: boolean;
  host?: string;
  id: string;
  internet?: boolean;
  key_saved?: boolean;
  kind: string;
  known?: string;
  name: string;
  path?: string;
  port?: number;
  seen?: string;
  size_bytes?: number;
  spread?: BackupSpread;
  user?: string;
  why?: string;
}

export interface BackupPlugged {
  at?: string;
  bytes: number;
  free_bytes?: number;
  label?: string;
  locked?: boolean;
  model: string;
  ours?: boolean;
  risk?: string;
  serial: string;
  why?: string;
}

export interface BackupPrepared {
  drive: BackupDrive;
  key?: string;
}

export interface BackupProven {
  at: string;
  bytes: number;
  damaged?: string[];
  error?: string;
  files: number;
  version: string;
  whole: boolean;
  without: number;
}

export interface BackupRules {
  brake_percent: number;
  close_drives: boolean;
  freeze: boolean;
  internet: BackupInternet;
  leave: string[];
  reread: boolean;
  stale_days: number;
  tell: string;
  wait_parity: boolean;
}

export interface BackupRun {
  back?: boolean;
  began: string;
  bytes: number;
  copied_bytes: number;
  copied_files: number;
  ended?: string;
  error?: string;
  files: number;
  id: string;
  job: string;
  name: string;
  notes?: string[];
  sent_bytes?: number;
  state: string;
  version?: string;
  why: string;
}

export interface BackupSSHKey {
  key: string;
}

export interface BackupSeed {
  serial: string;
}

export interface BackupSent {
  sent_bytes: number;
}

export interface BackupServer {
  password?: string;
  place: BackupPlace;
}

export interface BackupServerSeen {
  fingerprint: string;
  free_bytes?: number;
  in: boolean;
  known: string;
  our_key: string;
  rsync?: string;
  size_bytes?: number;
  why?: string;
}

export interface BackupSet {
  id: string;
  items: string[];
  leave?: string[];
  name: string;
}

export interface BackupSize {
  at: string;
  bytes: number;
  files: number;
}

export interface BackupSpread {
  drives: BackupOnDrive[];
  over?: string[];
  unknown?: string[];
}

export interface BackupUnit {
  bytes: number;
  changed?: number;
  files: number;
  flat?: boolean;
  from: string;
  gone?: number;
  name: string;
  of: string;
}

export interface BackupUnlock {
  key: string;
}

export interface BackupValues {
  values: Record<string, string>;
}

export interface BackupVersionSeen {
  bytes?: number;
  copied_bytes?: number;
  damaged?: number;
  drive?: string;
  files?: number;
  made: string;
  name: string;
  notes?: number;
  on?: string;
  proved?: string;
  units: BackupUnit[];
}

export interface BackupVersions {
  away?: string[];
  job: string;
  search: boolean;
  versions: BackupVersionSeen[];
}

export interface BackupView {
  drives: BackupPlugged[];
  jobs: BackupJobSeen[];
  measuring: boolean;
  meter: BackupMeter;
  meter_until: string;
  offer_trial: boolean;
  parity: boolean;
  places: BackupPlaceSeen[];
  rules: BackupRules;
  runs: BackupRun[];
  sets: BackupSet[];
  shares: number;
  sizes: Record<string, BackupSize>;
  without: string[];
  zone: string;
}

export interface BackupWish {
  passphrase?: string;
  password: string;
}

export interface BackupYes {
  yes: boolean;
}

export interface BayDrive {
  bay?: number;
  device: string;
  id: string;
  lamp?: boolean;
  lit?: boolean;
  port: string;
}

export interface BayView {
  connected: BayDrive[];
  notes: Record<string, string>;
  racks: BaysRack[];
}

export interface BaysRack {
  columns: number;
  drives: string[];
  name: string;
  rows: number;
}

export interface BaysSettings {
  notes: Record<string, string>;
  racks: BaysRack[];
}

export interface Blink {
  drive: string;
  on: boolean;
}

export interface Board {
  bios: string;
  bios_date: string;
  maker: string;
  model: string;
}

export interface BootLine {
  error?: string;
  line: string;
}

export interface BootView {
  all: BootoptOption[];
  coming: string;
  cores: BootoptCore[];
  devices: VmDevice[];
  former?: BootoptSettings;
  menu?: BootoptMenu;
  running: string;
  settings: BootoptSettings;
  state: string;
  unknown?: string;
  why?: string;
}

export interface BootoptCore {
  slow?: boolean;
  threads: number[];
}

export interface BootoptHeld {
  at: string;
  is: string;
}

export interface BootoptMenu {
  memory?: boolean;
  usual: string;
  wait_seconds: number;
}

export interface BootoptOption {
  description: string;
  group: string;
  key: string;
  name: string;
  options: string;
  warning?: string;
}

export interface BootoptOwn {
  note: string;
  options: string;
}

export interface BootoptParam {
  driver: string;
  name: string;
  value: string;
}

export interface BootoptSettings {
  cores: string;
  devices: BootoptHeld[];
  more: string;
  off?: string[];
  own?: BootoptOwn[];
  params?: BootoptParam[];
  use: string[];
}

export interface Bundle {
  apps: string[];
  name: string;
  was?: string;
}

export interface BundlePackage {
  devices?: string[];
  kernel: string;
  kind?: string;
  licence: string;
  modules: string[];
  name: string;
  sha256: string;
  size: number;
  stable?: boolean;
  title: string;
  version: string;
}

export interface Busy {
  busy: number;
  total: number;
}

export interface CPU {
  cores: number;
  energy: Energy[];
  list: Core[];
  load: Busy[];
  model: string;
  threads: number;
}

export interface CardFor {
  kind: string;
  name: string;
}

export interface CardLimit {
  mhz?: number;
  watts?: number;
}

export interface CardSample {
  celsius?: number;
  memory_used?: number;
  percent: number;
  time: string;
  watts?: number;
}

export interface CardSeen {
  address: string;
  by?: string;
  cap_mhz?: number;
  cap_watts?: number;
  celsius?: number;
  clock_mhz?: number;
  decode_percent?: number;
  driver: string;
  encode_percent?: number;
  fan_percent?: number;
  fan_rpm?: number;
  held?: boolean;
  lanes?: number;
  least_clock_mhz?: number;
  least_watts?: number;
  limit_watts?: number;
  memory?: number;
  memory_clock_mhz?: number;
  memory_used?: number;
  most_clock_mhz?: number;
  most_lanes?: number;
  most_pcie?: number;
  most_watts?: number;
  name: string;
  parts: GraphicsPart[];
  past: CardSample[];
  pcie?: number;
  percent?: number;
  sessions?: number;
  slow_by?: string[];
  state?: string;
  top_clock_mhz?: number;
  users: ProgramsHolder[];
  usual_watts?: number;
  watts?: number;
  wrong?: string;
}

export interface Care {
  controllers: Record<string, string>;
  extended_test_days: number;
  full_of: Record<string, number[]>;
  full_percent: number;
  groups: string[][];
  more_signs: number[];
  quiet_signs: string[];
  read_every_minutes: number;
  short_test_days: number;
  sleep_after: Record<string, number>;
  sleep_after_minutes: number;
  too_hot: Record<string, number[]>;
  too_hot_of: Record<string, number[]>;
  urgent_percent: number;
}

export interface CertSeen {
  by: string;
  ends: string;
  fingerprint: string;
  names: string[];
  own: boolean;
}

export interface Check {
  advice?: string;
  began: string;
  by: string;
  correct?: boolean;
  ended?: string;
  errors: number;
  outcome?: string;
  percent: number;
  places?: number[];
}

export interface CheckIn {
  anyway: boolean;
  error?: string;
  heard?: string;
  holds?: string;
  lock: number;
  lock_at?: string;
  state: string;
}

export interface Client {
  encrypted: boolean;
  files: number;
  from: string;
  shares: string[];
  since?: string;
  version?: string;
  who?: string;
}

export interface ClockSeen {
  asked?: string;
  by_hand: boolean;
  now: string;
  off_ms?: number;
  right: boolean;
  server?: string;
  time_zone: string;
  usual_servers: string[];
  why?: string;
}

export interface ClockSet {
  time: string;
}

export interface ClockTried {
  good: boolean;
  off_ms: number;
  server: string;
  took_ms: number;
  why?: string;
}

export interface ClockTry {
  server: string;
}

export interface Clocks {
  boost?: boolean;
  driver?: string;
  least_mhz?: number;
  mhz: number[];
  modes: string[];
  most_mhz?: number;
  own_mode?: string;
}

export interface Codes {
  recovery: string[];
}

export interface Coming {
  array: boolean;
  backup?: BackupOffer;
  docker: ComingDocker;
  from?: string;
  left: string[];
  network?: ComingNet;
  others: string[];
  pictures: string[];
  plans: ComingPlan[];
  plugins: ComingPlugin[];
  pools: ComingPool[];
  scripts: ComingScript[];
  server?: string;
  settings: OwnSetting[];
  shares?: ShareOffer;
  sticks: TakeoverStick[];
  users?: UsersOffer;
  version?: string;
  vms: ComingVMs;
  vpn?: ComingVPN;
}

export interface ComingDocker {
  apps: ComingItem[];
  groups: ComingItem[];
  image: string;
  images: boolean;
  networks: DockerNetwork[];
  notes: string[];
  on: boolean;
  pool: string;
  why?: string;
}

export interface ComingItem {
  here: boolean;
  name: string;
  notes: string[];
  risks: string[];
  start: boolean;
  used: boolean;
}

export interface ComingNet {
  config: NetworkConfig;
  notes: string[];
  sure: boolean;
}

export interface ComingPlan {
  children: boolean;
  dataset: string;
  days: number;
  here: boolean;
  hours: number;
  months: number;
  notes: string[];
  there: boolean;
  weeks: number;
  years: number;
}

export interface ComingPlugin {
  here?: string;
  name: string;
  package?: string;
}

export interface ComingPool {
  drives: number;
  here: boolean;
  name: string;
}

export interface ComingScript {
  here: boolean;
  known?: string[];
  name: string;
  plan: string;
  says?: string;
  text: string;
  unraid: boolean;
  when: string;
}

export interface ComingVMs {
  image: string;
  machines: ComingItem[];
  on: boolean;
  pool: string;
  why?: string;
}

export interface ComingVPN {
  here: boolean;
  notes: string[];
}

export interface ConfigView {
  copies: Copies;
  counts: Record<string, number>;
  encrypted: string[];
  ending?: Ending;
  last: CopyLast;
  list: Copy[];
  parts: Part[];
  stale: boolean;
  stops: string[];
  stops_erase: string[];
  trial: boolean;
  undo?: Undo;
}

export interface Confirm {
  key: string;
}

export interface CoolingFan {
  can: boolean;
  key: string;
  name: string;
  percent?: number;
  rpm?: number;
}

export interface CoolingRule {
  by: string[];
  cool: number;
  fan: string;
  least: number;
  name?: string;
  warm: number;
}

export interface CoolingSensor {
  celsius?: number;
  high?: number;
  key: string;
  kind: string;
  name: string;
}

export interface CoolingSet {
  rules: CoolingRule[];
}

export interface CoolingView {
  chips: string[];
  drives?: number;
  fans: CoolingFan[];
  problem?: string;
  rules: CoolingRule[];
  running: boolean;
  sensors: CoolingSensor[];
}

export interface Copies {
  folder: string;
  has_passphrase: boolean;
  keep: number;
  on: boolean;
  passphrase?: string;
}

export interface Copy {
  bytes: number;
  made: string;
  name: string;
}

export interface CopyLast {
  at?: string;
  error?: string;
}

export interface Core {
  kind?: string;
  threads: number[];
}

export interface CoreRow {
  cpus?: number;
  id: string;
  kind: string;
  name: string;
  running: boolean;
  threads: string;
}

export interface CoreView {
  coming: string;
  cores: BootoptCore[];
  reserved: string;
  rows: CoreRow[];
}

export interface Cores {
  kept?: string;
  rows: CoreRow[];
}

export interface DatasetChange {
  change_rule: boolean;
  hidden?: boolean;
  name: string;
  remind_days?: number;
  rule: ZfsRule;
  settings: ZfsSettings;
}

export interface DatasetFolder {
  dataset: string;
  folder: string;
}

export interface DatasetKey {
  file?: string;
  key?: string;
  name: string;
}

export interface DatasetRename {
  name: string;
  to: string;
}

export interface DdnsName {
  ipv6: boolean;
  name: string;
  provider: string;
  token?: string;
  url?: string;
  user?: string;
}

export interface DdnsSeen {
  fails?: number;
  ip4?: string;
  ip6?: string;
  ipv6: boolean;
  name: string;
  provider: string;
  token: boolean;
  updated?: string;
  url?: string;
  user?: string;
  why?: string;
}

export interface DdnsSettings {
  names: DdnsName[];
  on: boolean;
}

export interface DdnsView {
  checked?: string;
  ip4?: string;
  ip6?: string;
  names: DdnsSeen[];
  on: boolean;
  why?: string;
}

export interface DeviceAnswer {
  picture?: string;
  picture_size?: number;
  text?: string;
}

export interface DeviceChange {
  again?: boolean;
  behind?: string[];
  home?: boolean;
  may: string;
  new?: boolean;
  off?: boolean;
  own_password?: string;
  public_key?: string;
  to?: string[];
}

export interface DevicesView {
  board?: string;
  changes: GearChange[];
  devices: GearDevice[];
  disks: DiskAt[];
  kept: BootoptHeld[];
  nets: GearNet[];
  state?: string;
  ups?: string;
  usb: GearUSB[];
  why?: string;
}

export interface Disk {
  bytes: number;
  device: string;
  formatting?: number;
  holds: string[];
  id: string;
  model: string;
  other?: string;
  reformat?: number;
  refuse?: string[];
  serial: string;
}

export interface DiskAt {
  boot?: boolean;
  bytes: number;
  model?: string;
  name: string;
}

export interface DiskTest {
  began: string;
  by: string;
  ended: string;
  kind: string;
  outcome: string;
  text?: string;
}

export interface DockerAbout {
  data: boolean;
  version: string;
}

export interface DockerApp {
  address?: string;
  category?: string;
  command?: string;
  comment?: string;
  cpus?: string;
  devices?: DockerDevice[];
  folders?: DockerFolder[];
  from?: string;
  gpu?: DockerGPU;
  group?: string;
  icon?: string;
  image: string;
  labels?: Record<string, string>;
  mac?: string;
  memory_mb?: number;
  more_networks?: DockerLink[];
  name: string;
  needs?: string;
  network: string;
  options?: string;
  order?: number;
  pages?: DockerPages;
  ports?: DockerPort[];
  privileged?: boolean;
  processes?: number;
  recipe?: string;
  restart: string;
  shell?: string;
  start: boolean;
  stop_seconds?: number;
  tailscale?: string;
  tailscale_accept?: boolean;
  tailscale_exit?: string;
  tailscale_exit_home?: boolean;
  tailscale_open?: boolean;
  tailscale_web?: number;
  updates?: string;
  variables?: DockerVariable[];
  wait_seconds?: number;
  web?: string;
}

export interface DockerDaemon {
  appdata: string;
  build: boolean;
  check_updates: boolean;
  copy?: string;
  enabled: boolean;
  log_mb: number;
  networks: DockerNetwork[];
  pool: string;
  processes: number;
  reach: boolean;
  stop_seconds: number;
  updates: DockerRenew;
  versions: number;
}

export interface DockerDevice {
  advanced?: boolean;
  help?: string;
  inside?: string;
  outside: string;
  required?: boolean;
  title?: string;
  usual?: string;
}

export interface DockerFolder {
  advanced?: boolean;
  follow?: boolean;
  help?: string;
  inside: string;
  outside: string;
  read_only?: boolean;
  required?: boolean;
  share?: boolean;
  title?: string;
  usual?: string;
}

export interface DockerFolderSeen {
  inside: string;
  outside: string;
}

export interface DockerFound {
  about?: string;
  bytes: number;
  folders: DockerFolder[];
  here: boolean;
  image: string;
  page?: string;
  ports: DockerPort[];
  title?: string;
  user?: string;
  variables: DockerVariable[];
  version?: string;
}

export interface DockerGPU {
  card: string;
  compute?: boolean;
  containers?: Record<string, DockerGPUPart>;
  image?: string;
  values?: Record<string, string>;
}

export interface DockerGPUPart {
  compute?: boolean;
  image?: string;
  values?: Record<string, string>;
}

export interface DockerGone {
  app?: DockerApp;
  name: string;
  stack?: DockerStack;
  when: string;
}

export interface DockerInNet {
  address?: string;
  name: string;
}

export interface DockerLink {
  address?: string;
  network: string;
}

export interface DockerLoad {
  cpu_percent: number;
  memory_bytes: number;
  server_percent: number;
}

export interface DockerLookBox {
  build?: string;
  folders: DockerLookFolder[];
  image: string;
  name: string;
  networks: string[];
  ports: DockerLookPort[];
}

export interface DockerLookFolder {
  inside: string;
  instead?: string;
  missing?: boolean;
  outside: string;
  read_only?: boolean;
  volume?: boolean;
  why?: string;
}

export interface DockerLookNet {
  missing?: boolean;
  name: string;
  outer: boolean;
}

export interface DockerLookPort {
  by?: string;
  free?: number;
  inside: number;
  outside: number;
  protocol: string;
}

export interface DockerLookValue {
  given: boolean;
  must: boolean;
  name: string;
  secret: boolean;
  usual?: string;
}

export interface DockerLooking {
  base?: string;
  comment?: string;
  compose: string;
  env?: string;
  from?: string;
  go?: boolean;
  gpu?: DockerGPU;
  home?: string;
  name: string;
  order?: number;
  override?: string;
  recipe?: string;
  risks?: string[];
  start: boolean;
  updates?: string;
  web?: Record<string, string>;
}

export interface DockerMistake {
  file: string;
  line?: number;
  text: string;
}

export interface DockerNetSeen {
  driver: string;
  gateway?: string;
  internal?: boolean;
  kind: string;
  name: string;
  parent?: string;
  range?: string;
  stack?: string;
  subnet?: string;
  there: boolean;
  used: DockerInNet[];
}

export interface DockerNetwork {
  driver: string;
  gateway?: string;
  internal?: boolean;
  name: string;
  parent?: string;
  range?: string;
  subnet?: string;
}

export interface DockerOffer {
  address: string;
  gateway?: string;
  have: boolean;
  name: string;
  near: string[];
  network: DockerNetwork;
  router: boolean;
  wifi?: boolean;
}

export interface DockerPages {
  donate?: string;
  more?: string;
  project?: string;
  registry?: string;
  support?: string;
}

export interface DockerPart {
  bytes: number;
  count: number;
  free: number;
}

export interface DockerPort {
  advanced?: boolean;
  help?: string;
  inside: number;
  local?: boolean;
  outside: number;
  protocol: string;
  required?: boolean;
  title?: string;
  usual?: string;
}

export interface DockerPortSeen {
  inside: number;
  outside: number;
  protocol: string;
}

export interface DockerRenew {
  at: string;
  days: number;
  on: boolean;
}

export interface DockerSaid {
  goes: boolean;
  lines: string[];
  made: string[];
}

export interface DockerSeen {
  address?: string;
  app: boolean;
  changed: boolean;
  comment?: string;
  fault?: string;
  folders: DockerFolderSeen[];
  foreign?: boolean;
  from?: string;
  group?: string;
  guess?: boolean;
  icon: boolean;
  id?: string;
  image: string;
  mac?: string;
  made?: string;
  name: string;
  network: string;
  order: number;
  own_icon?: boolean;
  page?: string;
  pages?: DockerPages;
  ports: DockerPortSeen[];
  recipe?: string;
  service?: string;
  stack?: string;
  start: boolean;
  state: string;
  status?: string;
  task?: TaskTask;
  update: boolean;
  wait_seconds?: number;
  why?: string;
}

export interface DockerSpace {
  at?: string;
  builds: DockerPart;
  busy?: boolean;
  containers: DockerPart;
  images: DockerPart;
  volumes: DockerPart;
}

export interface DockerStack {
  comment?: string;
  compose: string;
  env?: string;
  from?: string;
  go?: boolean;
  gpu?: DockerGPU;
  home?: string;
  name: string;
  order?: number;
  override?: string;
  recipe?: string;
  risks?: string[];
  start: boolean;
  updates?: string;
  web?: Record<string, string>;
}

export interface DockerStackLook {
  blank: string[];
  containers: DockerLookBox[];
  name: string;
  networks: DockerLookNet[];
  problems: DockerMistake[];
  risks: string[];
  values: DockerLookValue[];
}

export interface DockerStackSeen {
  comment?: string;
  fault?: string;
  from?: string;
  name: string;
  order: number;
  recipe?: string;
  start: boolean;
  state: string;
  task?: TaskTask;
  update: boolean;
  why?: string;
}

export interface DockerVariable {
  advanced?: boolean;
  choices?: string[];
  empty?: boolean;
  help?: string;
  name: string;
  required?: boolean;
  secret?: boolean;
  title?: string;
  usual?: string;
  value: string;
}

export interface DockerVersion {
  by?: string;
  compose: string;
  env?: string;
  id: string;
  override?: string;
  when: string;
}

export interface DockerView {
  apps: DockerSeen[];
  checked?: string;
  checking?: boolean;
  failed?: string;
  notes: string[];
  stacks: DockerStackSeen[];
  state: string;
  why?: string;
}

export interface DockerVolumeSeen {
  bare: boolean;
  bytes: number;
  name: string;
  stack?: string;
  used: string[];
}

export interface Drive {
  alerts: Alert[];
  celsius?: number;
  device: string;
  errors_uncorrected: number;
  failing?: boolean;
  hours?: number;
  id: string;
  kind: string;
  name?: string;
  power?: string;
  read?: string;
  restless?: string;
  sectors_replaced: number;
  sectors_unreadable: number;
  silent?: boolean;
  since?: string;
  test_percent_left?: number;
  testing?: string;
  tests: DiskTest[];
  transfer_errors: number;
  trouble?: string;
  wakes: Wake[];
  wear_percent?: number;
  wwn?: string;
}

export interface DriverFault {
  count: number;
  driver: string;
  lines: LogviewLine[];
}

export interface DriverMore {
  author?: string;
  file?: string;
  licence?: string;
  params: GearParam[];
}

export interface DriverWish {
  off: string[];
  params: BootoptParam[];
}

export interface DriversView {
  drivers: GearDriver[];
  faults: DriverFault[];
  kernel: string;
  nvidia?: ExtraView;
  off: string[];
  old: GearOld[];
  params: BootoptParam[];
  sdr?: GearSDRView;
  state?: string;
  why?: string;
  without: VmDevice[];
}

export interface Ending {
  at: string;
  by: string;
  what: string;
}

export interface Energy {
  most: number;
  used: number;
}

export interface Erase {
  erase: string;
}

export interface Event {
  command?: string;
  kind: string;
  op: number;
  step?: number;
  text?: string;
  time: string;
}

export interface Expert {
  order: string;
  requests: number;
  stripes: number;
}

export interface Extra {
  own_password?: string;
  text: string;
}

export interface ExtraAhead {
  kernel: string;
  state: string;
  why?: string;
}

export interface ExtraFormat {
  bits: number;
  name: string;
  read: boolean;
  write: boolean;
}

export interface ExtraSeen {
  devices?: string[];
  file: string;
  fits: boolean;
  kind: string;
  size: number;
  stable?: boolean;
  version: string;
  why?: string;
}

export interface ExtraView {
  ahead?: ExtraAhead;
  auto: boolean;
  choice: string;
  folder?: string;
  from: string;
  kernel: string;
  loaded?: string;
  newer?: string;
  newest?: string;
  nouveau?: string[];
  offers: ExtraSeen[];
  package?: BundlePackage;
  state: string;
  usual?: string;
  why?: string;
}

export interface Factor {
  picture: string;
  picture_size: number;
  secret: string;
  uri: string;
}

export interface FileAt {
  name: string;
  path: string;
}

export interface FilePut {
  name: string;
}

export interface FileText {
  path: string;
  text: string;
  time?: string;
}

export interface FilesAsk {
  from: string[];
  to?: string;
}

export interface FilesBefore {
  free_bytes?: number;
  late?: boolean;
  more?: number;
  size: FilesSize;
  twice: FilesTwice[];
  uses: FilesUse[];
}

export interface FilesDetail {
  entry: FilesEntry;
  former?: boolean;
  on: string[];
  path: string;
  share: string;
  uses: FilesUse[];
}

export interface FilesEntry {
  bytes: number;
  group: string;
  kind: string;
  mode: string;
  name: string;
  on?: string;
  owner: string;
  share?: boolean;
  time: string;
  to?: string;
}

export interface FilesFolders {
  here: string[];
  more?: number;
  path: string;
  up?: string;
}

export interface FilesHit {
  bytes: number;
  kind: string;
  line?: string;
  line_at?: number;
  path: string;
  time: string;
}

export interface FilesHits {
  busy: boolean;
  from: number;
  full?: boolean;
  id: string;
  list: FilesHit[];
  seen: number;
  why?: string;
}

export interface FilesInside {
  entries: FilesInsideEntry[];
  kind: string;
  locked?: boolean;
  more?: number;
}

export interface FilesInsideEntry {
  bytes: number;
  kind: string;
  locked?: boolean;
  name: string;
  time?: string;
}

export interface FilesJob {
  all_bytes: number;
  all_files: number;
  bad: number;
  began?: string;
  bytes: number;
  changed: number;
  clash?: string;
  ended?: string;
  files: number;
  from: string[];
  id: string;
  now?: string;
  problems: string[];
  skipped: number;
  state: string;
  to?: string;
  twins?: FilesTwin[];
  undo?: boolean;
  undoes?: string;
  what: string;
  why?: string;
}

export interface FilesNames {
  groups: string[];
  owners: string[];
}

export interface FilesOrder {
  clash?: string;
  each?: Record<string, string>;
  from: string[];
  inside?: string;
  least_bytes?: number;
  name?: string;
  only?: string[];
  rights?: FilesRights;
  to?: string;
  what: string;
}

export interface FilesPart {
  bytes: number;
  files: number;
  name: string;
}

export interface FilesQuery {
  kind?: string;
  least_bytes?: number;
  most_bytes?: number;
  name?: string;
  path: string;
  since?: string;
  text?: string;
  until?: string;
}

export interface FilesRights {
  group?: string;
  inside?: boolean;
  others?: string;
  ours?: string;
  own?: string;
  owner?: string;
}

export interface FilesSize {
  bytes: number;
  files: number;
  folders: number;
  on: FilesPart[];
  part?: boolean;
}

export interface FilesTwice {
  bytes: number;
  kind: string;
  name: string;
  there_bytes: number;
  there_kind: string;
  there_time: string;
  time: string;
}

export interface FilesTwin {
  bytes: number;
  paths: string[];
  times: string[];
}

export interface FilesUse {
  kind: string;
  name: string;
  path: string;
}

export interface FilesVersion {
  at: string;
  btrfs?: boolean;
  bytes: number;
  kind: string;
  made?: string;
  path: string;
  same?: boolean;
  snapshot: string;
  time: string;
}

export interface FilesView {
  entries: FilesEntry[];
  free_bytes?: number;
  more?: number;
  path: string;
}

export interface Finding {
  do?: string;
  guide?: string;
  key: string;
  level: string;
  page?: string;
  title: string;
  why?: string;
}

export interface FirewallPort {
  port: number;
  protocol: string;
  to?: number;
  what?: string;
}

export interface FirewallService {
  all: boolean;
  ports: string[];
  what: string;
}

export interface FirewallSettings {
  everyone: boolean;
  networks?: string[];
  off: boolean;
  ports?: FirewallPort[];
}

export interface FirewallView {
  everyone: boolean;
  home: string[];
  networks?: string[];
  off: boolean;
  paused?: boolean;
  ports?: FirewallPort[];
  services: FirewallService[];
  why?: string;
}

export interface First {
  name: string;
  password: string;
  terms?: number;
}

export interface FolderFor {
  for: string;
  name: string;
  path: string;
}

export interface Forgotten {
  code: string;
  name: string;
  password: string;
}

export interface GearChange {
  at?: string;
  name: string;
  was?: string;
  what: string;
}

export interface GearDevice {
  battery?: boolean;
  busy?: string;
  by?: string;
  can_reset?: boolean;
  class?: string;
  disks: string[];
  driver?: string;
  group?: string;
  held: boolean;
  id: string;
  kind: string;
  link?: GearLink;
  name: string;
  nets?: string[];
  number?: string;
  ports?: number;
  ports_used?: number;
  screen?: boolean;
  sort: string;
  virtual?: boolean;
}

export interface GearDriver {
  by: string[];
  description?: string;
  devices: string[];
  foreign: boolean;
  name: string;
  needed?: string;
  off?: boolean;
  runs: string[];
  set?: boolean;
  size_bytes: number;
  sort: string;
  uses: number;
  version?: string;
}

export interface GearLink {
  drives?: number;
  gbs?: number;
  inside?: boolean;
  most_speed: number;
  most_width: number;
  narrow?: boolean;
  need?: number;
  nets?: number;
  slot_speed?: number;
  slot_width?: number;
  slow?: string;
  speed: number;
  ssds?: boolean;
  width: number;
}

export interface GearNet {
  at?: string;
  driver?: string;
  mbit?: number;
  model?: string;
  most_mbit?: number;
  name: string;
  other_most_mbit?: number;
  plugged: boolean;
  slow?: string;
  wifi?: boolean;
}

export interface GearOld {
  done?: boolean;
  driver: string;
  name?: string;
  off?: boolean;
  value?: string;
  why?: string;
}

export interface GearParam {
  description?: string;
  kind?: string;
  name: string;
  now?: string;
}

export interface GearSDRView {
  drivers: string[];
  held: number;
  sticks: number;
  tv: boolean;
}

export interface GearUSB {
  at: string;
  busy?: string;
  by?: string;
  disks: string[];
  driver?: string;
  hub?: boolean;
  id: string;
  in?: string;
  mbit?: number;
  name: string;
  ports?: number;
  root?: boolean;
  serial?: string;
  slow?: boolean;
}

export interface Going {
  jobs: string[];
  machines: string[];
  mover: boolean;
  open: Opened[];
  scripts: string[];
}

export interface Graphics {
  chip?: string;
  driver?: string;
  family?: string;
  name: string;
  number: string;
  place: string;
  users: CardFor[];
  uuid?: string;
}

export interface GraphicsCard {
  address: string;
  celsius?: number;
  clock_mhz?: number;
  decode_percent?: number;
  driver: string;
  encode_percent?: number;
  fan_percent?: number;
  fan_rpm?: number;
  lanes?: number;
  least_clock_mhz?: number;
  least_watts?: number;
  limit_watts?: number;
  memory?: number;
  memory_clock_mhz?: number;
  memory_used?: number;
  most_clock_mhz?: number;
  most_lanes?: number;
  most_pcie?: number;
  most_watts?: number;
  name: string;
  parts: GraphicsPart[];
  pcie?: number;
  percent?: number;
  sessions?: number;
  slow_by?: string[];
  state?: string;
  top_clock_mhz?: number;
  usual_watts?: number;
  watts?: number;
}

export interface GraphicsPart {
  busy: number;
  name: string;
  total: number;
}

export interface GraphsView {
  folder: string;
  state: HistoryState;
}

export interface GuestDrive {
  bytes: number;
  device: string;
  model: string;
  parts: GuestPart[];
  serial: string;
  usb: boolean;
}

export interface GuestKnown {
  auto: boolean;
  id: string;
  name: string;
  smb: ShareSMB;
  write: boolean;
}

export interface GuestPart {
  at?: string;
  bytes: number;
  device: string;
  filesystem: string;
  id: string;
  label?: string;
  locked?: boolean;
  ours?: boolean;
  read_only?: string;
  risk?: string;
  settings: GuestKnown;
  used_bytes?: number;
  why?: string;
  write: boolean;
}

export interface GuestSettings {
  auto: boolean;
  name: string;
  smb: ShareSMB;
  write: boolean;
}

export interface GuestView {
  drives: GuestDrive[];
  problems: string[];
}

export interface HealthPoint {
  celsius: number;
  crc: number;
  hours: number;
  pending: number;
  replaced: number;
  spare: number;
  test?: string;
  time: string;
  uncorrectable: number;
  unsafe_shutdowns: number;
  wear: number;
}

export interface HealthValue {
  failed?: string;
  id?: number;
  name: string;
  raw: string;
  says?: string;
  threshold?: number;
  value?: number;
  worst?: number;
}

export interface HealthView {
  notes: string[];
  points: HealthPoint[];
  verdict: string;
  why?: string;
}

export interface HelperSeen {
  fingerprint: string;
  url: string;
}

export interface HistoryLine {
  from: string;
  step: number;
  values: number[];
}

export interface HistoryState {
  dir?: string;
  series: number;
  why?: string;
  written_bytes: number;
}

export interface Hollow {
  empty: boolean;
}

export interface HomeCard {
  group?: string;
  hidden?: boolean;
  name: string;
  page?: string;
  title?: string;
}

export interface HomeLink {
  title: string;
  to: string;
}

export interface HomeLook {
  accent: string;
  angle?: number;
  back: string;
  blur?: number;
  clock?: string;
  dark: boolean;
  dim?: number;
  middle?: boolean;
  name?: string;
  on: boolean;
  one: string;
  round: number;
  size?: string;
  tiles: string;
  two?: string;
}

export interface HomeSeen {
  apps: HomeShown[];
  look?: HomeLook;
  picture?: string;
  settings: HomeSettings;
  title: string;
  why?: string;
}

export interface HomeSettings {
  apps: HomeCard[];
  groups: string[];
  look?: HomeLook;
  on: boolean;
  port: number;
  sign_in?: boolean;
  title?: string;
  widgets: HomeWidget[];
}

export interface HomeShown {
  comment?: string;
  group?: string;
  hidden?: boolean;
  icon: boolean;
  name: string;
  page?: string;
  title: string;
}

export interface HomeView {
  apps: HomeShown[];
  look?: HomeLook;
  picture?: string;
  title: string;
}

export interface HomeWidget {
  admin?: boolean;
  details?: boolean;
  engine?: string;
  everyone?: boolean;
  id: string;
  kept?: boolean;
  kind: string;
  lat?: number;
  links?: HomeLink[];
  lon?: number;
  place?: string;
  public_address?: boolean;
  secret?: string;
  service?: string;
  to?: string;
  user?: string;
  weather?: boolean;
  wide?: boolean;
}

export interface HomeWidgets {
  widgets: WidgetSeen[];
}

export interface IdleCard {
  can: boolean;
  mac: string;
  name: string;
  on: boolean;
}

export interface IdleSettings {
  wake_by_network: boolean;
}

export interface IdleView {
  busy: string[];
  can: boolean;
  cards: IdleCard[];
  error?: string;
  wake_by_network: boolean;
}

export interface ImageSeen {
  bytes: number;
  id: string;
  made: string;
  names: string[];
  used: string[];
}

export interface JournalDevice {
  bytes: number;
  days: number;
  last?: string;
  name: string;
  own: boolean;
}

export interface JournalSettings {
  days: number;
  keep: boolean;
  keep_runs: boolean;
  level: number;
  listen: number;
  megabytes: number;
  on_stick: boolean;
  port: number;
  receive: boolean;
  send: string;
  stick_until?: string;
  to: string;
}

export interface JournalView {
  days: number;
  devices: JournalDevice[];
  folder?: string;
  got: number;
  keep: boolean;
  keep_runs: boolean;
  keep_why?: string;
  level: number;
  listen: number;
  lost: number;
  megabytes: number;
  on_stick: boolean;
  port: number;
  receive: boolean;
  send: string;
  send_why?: string;
  sent: number;
  stick_until?: string;
  stick_why?: string;
  take_why?: string;
  to: string;
}

export interface KeepRule {
  days?: number;
  hours?: number;
  last?: number;
  months?: number;
  weeks?: number;
  years?: number;
}

export interface Kept {
  devices: string[];
}

export interface Keyboard {
  code: string;
  name: string;
}

export interface LanDirect {
  name: string;
  read: string[];
  write: string[];
}

export interface LanDomainNames {
  groups: string[];
  people: string[];
}

export interface LanDomainView {
  realm: string;
  short: string;
  why?: string;
  works: boolean;
}

export interface LanJoining {
  forget?: boolean;
  password: string;
  realm: string;
  user: string;
  where?: string;
}

export interface LanNFS {
  enabled: boolean;
  threads: number;
  version_3: boolean;
}

export interface LanSMB {
  discovery: boolean;
  enabled: boolean;
  encrypt: string;
  hide_dot_files: boolean;
  mac: boolean;
  multichannel: boolean;
  workgroup: string;
}

export interface LastRan {
  at: string;
  ended?: string;
  state: string;
  text?: string;
}

export interface Left {
  files: string[];
}

export interface Licence {
  name: string;
  of: string;
}

export interface LogPart {
  group: string;
  id: string;
  name?: string;
  none?: boolean;
}

export interface LogParts {
  boots: LogviewBoot[];
  parts: LogPart[];
}

export interface LogView {
  entries: LogviewEntry[];
  more: boolean;
}

export interface Login {
  code?: string;
  name: string;
  password: string;
}

export interface LogviewBoot {
  from: string;
  id: string;
  now?: boolean;
  to: string;
}

export interface LogviewEntry {
  count?: number;
  first?: string;
  from: string;
  kind: string;
  level: number;
  lines?: LogviewLine[];
  pid?: number;
  sign?: LogviewSign;
  text: string;
  time: string;
  unit?: string;
}

export interface LogviewLine {
  from: string;
  level: number;
  pid?: number;
  text: string;
  time: string;
  unit?: string;
}

export interface LogviewSign {
  from?: string;
  good: boolean;
  how?: string;
  off?: string;
  page?: boolean;
  user?: string;
  why?: string;
}

export interface LookFor {
  image: string;
  name?: string;
}

export interface Machine {
  clock_by_hand: boolean;
  description: string;
  http_port: number;
  https: boolean;
  https_port: number;
  idle_minutes: number;
  keep_commands: boolean;
  keyboard: string;
  no_boost: boolean;
  power_button: string;
  power_mode: string;
  screen_minutes: number;
  terminal: boolean;
  time_servers: string[];
  time_zone: string;
  trial?: Trying;
  updates: string;
}

export interface MachineSeen {
  machine: VmMachine;
  risks: string[];
  text: string;
}

export interface MachineText {
  id?: string;
  look?: boolean;
  text: string;
}

export interface Me {
  can: string[];
  description?: string;
  forgotten?: boolean;
  picture?: string;
  role?: string;
  safe?: boolean;
  second?: boolean;
  server: string;
  setup: boolean;
  tailscale?: boolean;
  terminal?: boolean;
  user?: string;
  version?: string;
}

export interface Measuring {
  shares: string[];
}

export interface Memory {
  available: number;
  cache: number;
  total: number;
  zfs: number;
}

export interface Merged {
  app?: DockerApp;
  differs: string[];
  stack?: DockerStack;
}

export interface Mover {
  last?: MoverRun;
  now?: MoverRun;
}

export interface MoverCare {
  at: string;
  compare: boolean;
  day?: number;
  during_parity_check: boolean;
  every: string;
  older_than_days: number;
  only_above_percent: number;
  weekday: string;
}

export interface MoverRun {
  began: string;
  by: string;
  bytes: number;
  ended?: string;
  file?: string;
  files: number;
  moved_files?: string[];
  state: string;
  stayed: number;
  stayed_files: MoverStayed[];
  total?: number;
  what?: string;
  why?: string;
}

export interface MoverStayed {
  path: string;
  why: string;
}

export interface Moving {
  shares?: string[];
}

export interface NamesName {
  app?: string;
  host: string;
  https_only?: boolean;
  off?: boolean;
  port?: number;
  to?: string;
}

export interface NamesPiHole {
  app?: string;
  on: boolean;
  password?: string;
  to?: string;
}

export interface NamesPiHoleSeen {
  app?: string;
  entered: string[];
  on: boolean;
  password: boolean;
  taken: string[];
  to?: string;
  why?: string;
}

export interface NamesSeen {
  announced: boolean;
  elsewhere: boolean;
  entered: boolean;
  host: string;
  https_only?: boolean;
  only?: string;
  public?: boolean;
  start?: string;
  to?: string;
  what: string;
  why?: string;
}

export interface NamesSettings {
  ending?: string;
  names: NamesName[];
  on: boolean;
}

export interface NamesTried {
  servers: NetworkAsked[];
}

export interface NamesTry {
  name?: string;
  servers: string[];
}

export interface NamesView {
  addresses: string[];
  ending?: string;
  names: NamesName[];
  on: boolean;
  pihole: NamesPiHoleSeen;
  seen: NamesSeen[];
  why?: string;
}

export interface Nearby {
  networks: NetworkAir[];
}

export interface Net {
  addresses: string[];
  mac: string;
  mbit?: number;
  name: string;
  received: number;
  sent: number;
  up: boolean;
}

export interface NetworkAddress {
  ipv4: string;
  ipv4_address?: string;
  ipv4_gateway?: string;
  ipv6: string;
  ipv6_address?: string;
  ipv6_gateway?: string;
}

export interface NetworkAir {
  ghz: string;
  name: string;
  open: boolean;
  percent: number;
  works: boolean;
}

export interface NetworkAnswers {
  pages: string[];
  shares: string[];
  ssh: string[];
}

export interface NetworkAsked {
  milliseconds?: number;
  server: string;
  why?: string;
  works: boolean;
}

export interface NetworkCard {
  mac: string;
  mbit?: number;
  model?: string;
  name: string;
  network?: string;
  percent?: number;
  plugged: boolean;
  wifi?: boolean;
}

export interface NetworkConfig {
  answers: NetworkAnswers;
  descriptions?: Record<string, string>;
  dns: string[];
  links: NetworkLink[];
  routes: NetworkRoute[];
  search: string[];
}

export interface NetworkConnection {
  addresses: string[];
  automatic?: boolean;
  cards?: string[];
  description?: string;
  device: string;
  id: string;
  mbit?: number;
  mtu?: number;
  received: number;
  routers: string[];
  sent: number;
  up: boolean;
  vlan?: number;
  wifi?: string;
}

export interface NetworkDetails {
  bad_received: number;
  bad_sent: number;
  best_mbit?: number;
  driver?: string;
  duplex?: string;
  firmware?: string;
  lost_received: number;
  lost_sent: number;
  mac: string;
  maker?: string;
  mbit?: number;
  mtu?: number;
  name: string;
  product?: string;
  slow?: boolean;
}

export interface NetworkLink {
  address: NetworkAddress;
  bond?: string;
  bridge: boolean;
  cards: string[];
  mtu?: number;
  vlans: NetworkVLAN[];
  wifi?: NetworkWiFi;
}

export interface NetworkPlace {
  automatic?: boolean;
  cards?: string[];
  device: string;
  id: string;
  vlan?: number;
}

export interface NetworkRoute {
  metric?: number;
  to: string;
  via: string;
}

export interface NetworkVLAN {
  address: NetworkAddress;
  bridge: boolean;
  id: number;
}

export interface NetworkView {
  addresses: string[];
  also: NetworkPlace[];
  cards: NetworkCard[];
  config: NetworkConfig;
  connections: NetworkConnection[];
  name_servers: string[];
  problem?: string;
  trying: boolean;
  until?: string;
}

export interface NetworkWay {
  device: string;
  metric?: number;
  of: string;
  to: string;
  via?: string;
}

export interface NetworkWiFi {
  country?: string;
  hidden?: boolean;
  known?: boolean;
  name: string;
  open?: boolean;
  password?: string;
}

export interface NewDataset {
  compression: string;
  in: string;
  name: string;
  password?: string;
  quota_bytes: number;
  record_size_bytes: number;
}

export interface NewName {
  to: string;
}

export interface NewPassword {
  new: string;
  old: string;
}

export interface NewSnapshot {
  children: boolean;
  dataset: string;
  name: string;
}

export interface NewToken {
  can: string[];
  created: string;
  description?: string;
  expires: string;
  from?: string;
  id: string;
  name: string;
  text: string;
  used?: string;
  user: string;
}

export interface NewWay {
  again: string;
  fingerprint?: string;
  key: string;
  name: string;
  pin?: string;
  secret?: string;
  stick?: string;
  url?: string;
}

export interface Notice {
  disk?: string;
  slot?: string;
  text: string;
}

export interface NotifyChat {
  id: string;
  name: string;
}

export interface NotifyFault {
  problem: string;
  since: string;
  waiting: number;
  way: string;
}

export interface NotifyLooks {
  containers: string;
  plugins: string;
  system: string;
}

export interface NotifyNotice {
  archived: boolean;
  do?: string;
  id: number;
  lasts: boolean;
  level: string;
  over?: string;
  page?: string;
  sort?: string;
  text?: string;
  time: string;
  title: string;
}

export interface NotifyPopUps {
  place: string;
  seconds: number;
  takes: string[];
}

export interface NotifyQuiet {
  from: string;
  on: boolean;
  to: string;
}

export interface NotifyReport {
  at: string;
  every: string;
}

export interface NotifySettings {
  look_for_updates: NotifyLooks;
  only_titles: boolean;
  pop_ups: NotifyPopUps;
  quiet: NotifyQuiet;
  report: NotifyReport;
  tell_solved: boolean;
  ways: NotifyWay[];
}

export interface NotifyView {
  faults: NotifyFault[];
  notices: NotifyNotice[];
  pop_ups: NotifyPopUps;
  sent: Record<string, string>;
}

export interface NotifyWay {
  from?: string;
  has_secret?: boolean;
  kind: string;
  level?: string;
  name: string;
  on: boolean;
  plain?: boolean;
  secret?: string;
  server?: string;
  takes: string[];
  to?: string[];
  url?: string;
  user?: string;
  was?: string;
}

export interface OpenGuest {
  key?: string;
  sure?: boolean;
  write: boolean;
}

export interface Opened {
  count: number;
  files?: string[];
  from?: string;
  who: string;
}

export interface Opening {
  key?: string;
  pin?: string;
}

export interface Operation {
  began: string;
  command: string;
  ended?: string;
  error?: string;
  id: string;
  state: string;
}

export interface Option {
  args: Args;
  best?: boolean;
  command?: string;
  text: string;
}

export interface OutgoingConfig {
  direct: string[];
  known: boolean;
  password?: string;
  server: string;
  tls: boolean;
  user: string;
}

export interface OutgoingTested {
  milliseconds?: number;
  why?: string;
  works: boolean;
}

export interface OwnPassword {
  own_password: string;
}

export interface OwnScript {
  own_password: string;
  script: ScriptScript;
  was?: string;
}

export interface OwnSetting {
  key: string;
  note?: string;
  now: string;
  title: string;
  was: string;
}

export interface PackageChoice {
  auto: boolean;
  version: string;
}

export interface Pair {
  cert: string;
  key: string;
}

export interface Part {
  alone: boolean;
  key: string;
  name: string;
  says?: string;
}

export interface Password {
  password: string;
}

export interface People {
  least_password: number;
  users: UsersUser[];
}

export interface PeopleRules {
  least_password: number;
}

export interface Person {
  comment?: string;
  password?: string;
  role?: string;
  shares?: boolean;
}

export interface Place {
  disk: string;
  erase?: string;
  slot: string;
}

export interface Plan {
  command: string;
  erases: string[];
  estimate_seconds?: number;
  expires: string;
  risks: string[];
  steps: string[];
  token: string;
}

export interface PlanAsk {
  plan: string;
}

export interface PlanNext {
  next: string[];
  zone: string;
}

export interface Planned {
  about?: boolean;
  days?: number;
  every?: string;
  kind: string;
  last?: LastRan;
  name?: string;
  needed: boolean;
  next?: string;
  of?: string;
  on: boolean;
  percent?: number;
  plan?: string;
  running?: boolean;
  why?: string;
}

export interface PluginAsk {
  help?: string;
  key: string;
  kind?: string;
  must?: boolean;
  of?: string[];
  title: string;
  usual?: string;
}

export interface PluginDevice {
  path: string;
  why: string;
}

export interface PluginFolder {
  inside: string;
  why: string;
  write?: boolean;
}

export interface PluginInstalled {
  added: string;
  folders: Record<string, string>;
  from?: string;
  plugin: PluginManifest;
  port?: number;
  values: Record<string, string>;
}

export interface PluginListed {
  have?: string;
  icon: boolean;
  id: string;
  list: string;
  plugin: PluginManifest;
}

export interface PluginLook {
  from?: string;
  id?: string;
  list?: string;
  text?: string;
}

export interface PluginManifest {
  about: string;
  author: string;
  command?: string;
  home?: string;
  id: string;
  image: string;
  memory_mb?: number;
  name: string;
  needs: PluginNeeds;
  page?: number;
  schema: number;
  settings: PluginAsk[];
  tile?: string;
  version: string;
}

export interface PluginNeeds {
  api: string[];
  devices: PluginDevice[];
  folders: PluginFolder[];
  host?: string;
  keep?: boolean;
  network?: boolean;
  notices?: boolean;
}

export interface PluginNotice {
  key: string;
  level?: string;
  text?: string;
  title: string;
}

export interface PluginOffer {
  grave: string[];
  plain: string[];
  plugin: PluginInstalled;
  was?: string;
}

export interface PluginSeen {
  added: string;
  asks?: boolean;
  folders: Record<string, string>;
  from?: string;
  newer?: string;
  plugin: PluginManifest;
  port?: number;
  secret?: string[];
  tile?: PluginTile;
  values: Record<string, string>;
  wrong?: string;
}

export interface PluginSelf {
  id: string;
  server: string;
  version: string;
}

export interface PluginTile {
  at?: string;
  lines: PluginTileLine[];
  note?: string;
}

export interface PluginTileLine {
  kind?: string;
  name: string;
  percent?: number;
  value: string;
}

export interface Pool {
  busy?: boolean;
  bytes?: number;
  degraded?: boolean;
  do?: string;
  drives: PoolDrive[];
  encrypted?: boolean;
  filesystem: string;
  health?: string;
  known: boolean;
  missing: string[];
  mounted?: string;
  moving?: string;
  name: string;
  notes: string[];
  open_at_start: boolean;
  problems: string[];
  profile?: string;
  scrub?: PoolScrub;
  scrub_percent?: number;
  state: string;
  trouble?: string;
  used_bytes?: number;
  uuid?: string;
  why?: string;
  work?: string;
  work_percent?: number;
}

export interface PoolCare {
  from: number;
  full_percent: number;
  scrub_days: number;
  trim_days: number;
  urgent_percent: number;
  zfs_memory_percent: number;
}

export interface PoolDrive {
  bytes: number;
  device: string;
  errors?: number;
  id: string;
  role?: string;
}

export interface PoolScrub {
  began: string;
  by?: string;
  ended?: string;
  files?: string[];
  fixed_bytes: number;
  lost: number;
  outcome?: string;
  why?: string;
}

export interface PortUse {
  app: boolean;
  by: string;
  port: number;
  protocol: string;
}

export interface PrepareGuest {
  key?: string;
  label: string;
  model: string;
  serial: string;
}

export interface Problem {
  code: string;
  error: string;
}

export interface Problems {
  at: string;
  list: Finding[];
  looked: string[];
  not: string[];
  weekly: boolean;
}

export interface ProblemsSet {
  weekly: boolean;
}

export interface ProgramEnd {
  force?: boolean;
  since: string;
}

export interface Programs {
  last?: string;
  on: boolean;
  refused: number;
  since: string;
  today: number;
  tries: Try[];
}

export interface ProgramsGroup {
  count: number;
  cpu_percent: number;
  id: string;
  in: number;
  memory_bytes: number;
  net: boolean;
  of: string;
  out: number;
  owner?: string;
  read: number;
  written: number;
}

export interface ProgramsHolder {
  name: string;
  of: string;
  owner?: string;
  path: string;
}

export interface ProgramsMore {
  children: number;
  command: string;
  cpu_percent: number;
  disks: string[];
  files: string[];
  fixed?: string;
  memory_bytes: number;
  name: string;
  of: string;
  owner?: string;
  parent?: number;
  pid: number;
  read: number;
  since: string;
  state: string;
  threads: number;
  user: string;
  written: number;
}

export interface ProgramsOn {
  on: boolean;
}

export interface ProgramsProgram {
  command: string;
  cpu_percent: number;
  fixed?: string;
  memory_bytes: number;
  name: string;
  of: string;
  owner?: string;
  parent?: number;
  pid: number;
  read: number;
  since: string;
  state: string;
  threads: number;
  user: string;
  written: number;
}

export interface ProgramsSample {
  cpu_percent: number;
  in: number;
  memory_bytes: number;
  out: number;
  read: number;
  time: string;
  written: number;
}

export interface ProgramsView {
  cores: number;
  groups: ProgramsGroup[];
  memory_bytes: number;
  programs: ProgramsProgram[];
}

export interface Proof {
  code: string;
  password: string;
  secret: string;
}

export interface PublicName {
  check: string;
  host: string;
  only?: string;
}

export interface PublicSeen {
  busy?: boolean;
  check: string;
  host: string;
  only?: string;
  renewed?: string;
  tried?: string;
  until?: string;
  why?: string;
}

export interface PublicSettings {
  admin_from_internet?: boolean;
  agreed: boolean;
  email: string;
  names: PublicName[];
  on: boolean;
  staging?: boolean;
}

export interface PublicView {
  admin_from_internet?: boolean;
  agreed: boolean;
  email: string;
  http: number;
  https: number;
  local: string[];
  names: PublicName[];
  on: boolean;
  safe: boolean;
  seen: PublicSeen[];
  staging?: boolean;
  terms?: string;
}

export interface PythonLibrary {
  name: string;
  newer?: string;
  version: string;
}

export interface PythonSeen {
  has: PythonLibrary[];
  id: string;
  libraries: string[];
  looked?: string;
  name: string;
  place?: string;
  pool?: string;
  script?: string;
  size: number;
  state: string;
  users: string[];
  why?: string;
}

export interface PythonSet {
  libraries: string[];
  name: string;
  own_password: string;
}

export interface PythonView {
  pip?: string;
  place: string;
  sets: PythonSeen[];
  tool: boolean;
  version: string;
  why?: string;
}

export interface Reach {
  url: string;
}

export interface Reached {
  addresses: Reach[];
}

export interface ReadStick {
  folder?: string;
  part?: string;
}

export interface Readings {
  read?: string;
  values: HealthValue[];
}

export interface Recovery {
  doubtful: string[];
  from_parity: string[];
  options: Option[];
  safe: string[];
  text: string;
}

export interface Reset {
  code?: string;
  given_up?: string[];
  name: string;
  part?: string;
  passphrases?: string[];
  password: string;
  unsaved: boolean;
  what: string;
}

export interface Restart {
  safe?: boolean;
}

export interface Restored {
  changes: string[];
  holds: string[];
  made: string;
  server: string;
  steps: string[];
  version: string;
}

export interface Restoring {
  backup?: string;
  copy?: string;
  parts?: string[];
  passphrase?: string;
  password: string;
  take: boolean;
}

export interface Routing {
  routes: NetworkWay[];
}

export interface RunLine {
  line: string;
}

export interface RunLog {
  began: string;
  bytes: number;
  ended?: string;
  how: string;
  id: string;
  kept: boolean;
  last?: string;
  lines: number;
}

export interface RunLogs {
  runs: RunLog[];
  why?: string;
}

export interface SDRWish {
  tv: boolean;
}

export interface SSHChange {
  new_password?: string;
  on: boolean;
  own_password?: string;
  password: boolean;
  port: number;
}

export interface SSHGone {
  print: string;
}

export interface SSHKey {
  key: string;
  own_password?: string;
}

export interface Schedule {
  correct?: boolean;
  day?: number;
  every: string;
  from: number;
  month?: number;
  to: number;
  weekday?: number;
}

export interface ScriptChecked {
  faults: ScriptFault[];
  kind: string;
}

export interface ScriptCopy {
  at: string;
  text: string;
}

export interface ScriptFault {
  line: number;
  text: string;
}

export interface ScriptPlan {
  limit?: number;
  off: boolean;
  when: string;
}

export interface ScriptRun {
  began: string;
  by: string;
  code: number;
  cut?: boolean;
  ended?: string;
  number: number;
}

export interface ScriptScript {
  comment?: string;
  libraries?: string[];
  limit?: number;
  name: string;
  off?: boolean;
  set?: string;
  storage: boolean;
  tell: boolean;
  text?: string;
  when: string;
}

export interface ScriptSeen {
  comment?: string;
  failed: boolean;
  id: string;
  kind: string;
  last?: ScriptRun;
  libraries?: string[];
  limit?: number;
  name: string;
  next?: string;
  off?: boolean;
  running: boolean;
  runs?: ScriptRun[];
  set?: string;
  storage: boolean;
  tell: boolean;
  text?: string;
  when: string;
  why?: string;
}

export interface ScriptText {
  text: string;
}

export interface Scripts {
  problems: string[];
  scripts: ScriptSeen[];
}

export interface ServerName {
  name: string;
}

export interface Service {
  busy_percent: number;
  clients: Client[];
  running: boolean;
}

export interface Settings {
  autostart: boolean;
  direct: LanDirect[];
  direct_off: boolean;
  disks: Care;
  expert: Expert;
  filesystem: string;
  mover: MoverCare;
  nfs: LanNFS;
  parity_check: Schedule;
  pools: PoolCare;
  shares: ShareCare;
  smb: LanSMB;
  writes: string;
}

export interface SetupSeen {
  finish?: string;
  steps: StepSeen[];
  values: ShownValue[];
}

export interface Several {
  shares: ShareShare[];
}

export interface ShareBundle {
  bytes: number;
  files: number;
  from: string;
  path: string;
  to: string;
}

export interface ShareCare {
  being_emptied: string[];
  exclude_disks: string[];
  include_disks: string[];
  new_share: ShareNew;
}

export interface ShareNFS {
  export: string;
  keep_owners: boolean;
  read: string[];
  security: string;
  trust_root: boolean;
  write: string[];
}

export interface ShareNew {
  hidden: boolean;
  minimum_free: string;
  primary: string;
  secondary: string;
  security: string;
}

export interface ShareOffer {
  exclude_disks: string[];
  include_disks: string[];
  notes: string[];
  shares: ShareShare[];
}

export interface SharePart {
  bytes: number;
  files: number;
  name: string;
}

export interface SharePlace {
  allocation: string;
  exclude_disks: string[];
  include_disks: string[];
  minimum_free: string;
  mover: string;
  primary: string;
  secondary: string;
  split_level: string;
}

export interface ShareRoom {
  began: string;
  bytes: number;
  ended?: string;
  files: number;
  now?: string;
  on: SharePart[];
  why?: string;
}

export interface ShareSMB {
  export: string;
  names: string;
  read: string[];
  security: string;
  time_machine: boolean;
  time_machine_size: string;
  write: string[];
}

export interface ShareSeen {
  comment: string;
  exists: boolean;
  free_bytes: number;
  name: string;
  nfs: ShareNFS;
  on: string[];
  placement: SharePlace;
  ready: boolean;
  set: boolean;
  size?: ShareRoom;
  smb: ShareSMB;
  system?: boolean;
  why?: string;
}

export interface ShareShare {
  comment: string;
  name: string;
  nfs: ShareNFS;
  placement: SharePlace;
  smb: ShareSMB;
}

export interface ShareShift {
  from: string[];
  into: string[];
  paths?: string[];
}

export interface ShareShiftDisk {
  bytes: number;
  name: string;
  then: number;
  used: number;
}

export interface ShareShiftPlan {
  ask: ShareShift;
  bytes: number;
  disks: ShareShiftDisk[];
  files: number;
  id: string;
  made: string;
  more: number;
  notes: string[];
  parts: ShareBundle[];
  stay: MoverStayed[];
}

export interface Shares {
  at: string;
  problems: string[];
  shares: ShareSeen[];
}

export interface Sharing {
  names: string[];
  nfs: Service;
  smb: Service;
}

export interface ShiftStart {
  plan: string;
}

export interface Shifting {
  error?: string;
  last?: MoverRun;
  now?: MoverRun;
  plan?: ShareShiftPlan;
}

export interface Shown {
  file: string;
  line: string;
  template: string;
}

export interface ShownValue {
  name: string;
  title: string;
  value: string;
}

export interface Sign {
  address?: string;
  program?: string;
}

export interface Slot {
  bytes: number;
  condition: string;
  detail?: string;
  device?: string;
  disk: string;
  encrypted?: boolean;
  errors: number;
  filesystem?: string;
  found?: string;
  from_parity?: boolean;
  locked?: boolean;
  mounted?: string;
  name: string;
  parity?: boolean;
  reads: number;
  room_bytes?: number;
  used_bytes?: number;
  writes: number;
}

export interface SnapshotAsk {
  comment: string;
  name: string;
  whole: boolean;
}

export interface SnapshotBack {
  name: string;
  newer: boolean;
}

export interface SnapshotClone {
  in: string;
  name: string;
  to: string;
}

export interface SnapshotHold {
  hold: boolean;
  names: string[];
}

export interface SnapshotsGone {
  names: string[];
}

export interface SpareListed {
  bytes: number;
  damage?: string[];
  device: string;
  errors?: number;
  free: number;
  model: string;
  role: string;
  serial: string;
  size: number;
  slots: SpareSlot[];
  usb: boolean;
  why?: string;
}

export interface SpareSlot {
  confirmed?: boolean;
  failed?: boolean;
  name: string;
  starts?: boolean;
  trial?: boolean;
  version?: string;
}

export interface SpareState {
  name: string;
  seen?: string;
  state: string;
  takes?: boolean;
  why?: string;
}

export interface Spin {
  asleep: boolean;
  drives: string[];
}

export interface Spun {
  stay: Record<string, string>;
}

export interface SshdKey {
  kind: string;
  name: string;
  print: string;
}

export interface SshdView {
  keys: SshdKey[];
  on: boolean;
  password: boolean;
  port: number;
  print?: string;
  running: boolean;
  why?: string;
}

export interface StartAsk {
  drive: string;
  erase: string;
  first: boolean;
  spare: boolean;
}

export interface StartDrive {
  bytes: number;
  copied: boolean;
  device: string;
  inside: boolean;
  moved?: boolean;
  name?: string;
  spare?: SpareState;
  uefi: boolean;
  work?: StartWork;
}

export interface StartPlace {
  bytes: number;
  device: string;
  holds: string[];
  model: string;
  other?: string;
  serial: string;
}

export interface StartWork {
  drive: string;
  ended?: string;
  error?: string;
  note?: string;
  percent: number;
  spare?: boolean;
}

export interface StepSeen {
  ended?: string;
  error?: string;
  interactive?: boolean;
  output?: string;
  state: string;
  title: string;
}

export interface StoreAbout {
  about: string;
  app?: DockerApp;
  asks: AppstoreAsk[];
  containers?: DockerLookBox[];
  docs?: string;
  finish?: string;
  good?: boolean;
  gpus?: AppstoreGPUChoice;
  group: boolean;
  have: boolean;
  help?: string;
  home?: AppstoreHomeAt;
  id: string;
  image?: string;
  kind: string;
  licence?: string;
  list: string;
  maker?: string;
  name: string;
  needs?: string[];
  note?: string;
  packer?: string;
  page?: string;
  recipe: string;
  risks: string[];
  show?: string[];
  source?: string;
  stack?: DockerStack;
  taken: DockerLookPort[];
  title: string;
}

export interface System {
  board: Board;
  booted: string;
  cpu: CPU;
  graphics: GraphicsCard[];
  kernel: string;
  memory: Memory;
  name: string;
  networks: Net[];
  now: string;
  version: string;
}

export interface SystemFolderView {
  failed?: string;
  folder: string;
  items: SystemItem[];
  moving: boolean;
  now: string;
  pools: string[];
  why?: string;
}

export interface SystemItem {
  bytes: number;
  name: string;
  what: string;
}

export interface SystemSettings {
  folder: string;
}

export interface TailBoxes {
  containers: TailnetBox[];
}

export interface TailnetBox {
  container: string;
  dns?: string;
  gone?: boolean;
  ips?: string[];
  name?: string;
  sign_in?: string;
  state: string;
  web?: string;
  why?: string;
}

export interface TailnetChange {
  accept: boolean;
  away?: boolean;
  closed: string[];
  exit: boolean;
  files?: string;
  names: boolean;
  networks: string[];
  on: boolean;
  own_password?: string;
  port?: number;
  relay?: number;
  server?: string;
  ssh: boolean;
  use?: string;
}

export interface TailnetDevice {
  active: boolean;
  at?: string;
  direct: boolean;
  dns?: string;
  exit: boolean;
  expired?: boolean;
  ip: string;
  ips?: string[];
  name: string;
  networks?: string[];
  online: boolean;
  owner?: string;
  peer?: boolean;
  received: number;
  relay?: string;
  rented?: boolean;
  seen?: string;
  sent: number;
  system?: string;
  used: boolean;
}

export interface TailnetLock {
  key?: string;
  keys: TailnetSigner[];
  on: boolean;
  out: TailnetShut[];
  own?: string;
  signed: boolean;
  trusted: boolean;
}

export interface TailnetNote {
  do?: string;
  text: string;
}

export interface TailnetPing {
  direct: boolean;
  ms: number;
  reached: boolean;
  relay?: string;
  why?: string;
}

export interface TailnetShut {
  ips?: string[];
  key: string;
  name: string;
}

export interface TailnetSign {
  key: string;
  own_password?: string;
}

export interface TailnetSigner {
  key: string;
  own?: boolean;
  votes: number;
}

export interface TailnetTest {
  ip: string;
}

export interface TailnetView {
  accept: boolean;
  away?: boolean;
  closed: string[];
  devices: TailnetDevice[];
  dns?: string;
  exit: boolean;
  files?: string;
  homes: string[];
  ips?: string[];
  listed: boolean;
  lock: TailnetLock;
  magic?: boolean;
  name?: string;
  names: boolean;
  near?: string;
  network?: string;
  networks: string[];
  notes: TailnetNote[];
  on: boolean;
  online: boolean;
  owner?: string;
  port?: number;
  relay?: number;
  server?: string;
  sign_in?: string;
  ssh: boolean;
  state: string;
  suffix?: string;
  tags?: string[];
  until?: string;
  use?: string;
  version?: string;
  via: boolean;
  waiting: boolean;
  why?: string;
}

export interface TakeOver {
  apps?: string[];
  backup?: boolean;
  docker?: boolean;
  groups?: string[];
  machines?: string[];
  pictures?: boolean;
  plans?: string[];
  pool?: string;
  scripts?: string[];
  settings?: string[];
  vms?: boolean;
  vpn?: boolean;
}

export interface Takeover {
  from: string;
  take: boolean;
}

export interface TakeoverBack {
  answer: string;
  first: string[];
  look: string[];
  why: string[];
}

export interface TakeoverNext {
  can: boolean;
  stick: string;
  why: string;
}

export interface TakeoverStick {
  name: string;
  part: string;
}

export interface TaskTask {
  about: string;
  args?: string;
  began: string;
  by?: string;
  done_bytes?: number;
  ended?: string;
  error?: string;
  id: string;
  kind: string;
  state: string;
  text?: string;
  total_bytes?: number;
  tries?: number;
}

export interface Template {
  address?: string;
  xml?: string;
}

export interface Terminal {
  cols: number;
  rows: number;
}

export interface TerminalSeen {
  id: string;
  title: string;
}

export interface Terms {
  at?: string;
  by?: string;
  now: number;
  read?: number;
}

export interface TermsRead {
  text: number;
}

export interface ThemeChoice {
  clock?: string;
  dark: string;
  dates?: string;
  degrees?: string;
  devices?: string;
  everybody: ThemeCommon;
  gauge?: string;
  holidays: ThemeHolidays;
  language?: string;
  light: string;
  mode: string;
  no_totals?: boolean;
  numbers?: string;
  own: ThemeTheme[];
  size?: string;
  start?: string;
  top_description?: boolean;
  top_full?: boolean;
  units?: string;
  users_in?: string;
  wwn?: boolean;
}

export interface ThemeCommon {
  clock?: string;
  dates?: string;
  language?: string;
}

export interface ThemeHolidays {
  no_backgrounds: boolean;
  off?: string[];
  on: boolean;
  seasons: boolean;
  south: boolean;
}

export interface ThemeTheme {
  bars?: string;
  colours: Record<string, string>;
  dark: boolean;
  glass: number;
  name: string;
  round: number;
  space: number;
  text: number;
  width: number;
}

export interface TokenWish {
  can: string[];
  days: number;
  description?: string;
  keep_end?: boolean;
  name: string;
  password: string;
}

export interface Traffic {
  device: string;
  read_bytes: number;
  written_bytes: number;
}

export interface TrialState {
  ended?: string;
  since: string;
}

export interface TrialView {
  but?: string[];
  error?: string;
  images: boolean;
  left: boolean;
  on: boolean;
  trial?: TrialState;
  work?: TaskTask;
}

export interface Tried {
  opens: string[];
  other: string[];
}

export interface Try {
  from: string;
  key?: string;
  name?: string;
  problem: string;
  request: string;
  time: string;
}

export interface Trying {
  key: string;
  until: string;
}

export interface TuneSettings {
  network: string;
  plain_cards: string[];
  write_after_seconds: number;
  write_begin_percent: number;
  write_cache_percent: number;
}

export interface Tuning {
  cards: string[];
  network: string;
  plain_cards: string[];
  write_after_seconds: number;
  write_begin_percent: number;
  write_cache_percent: number;
}

export interface TunnelAnswer {
  id?: string;
  notes?: string[];
}

export interface TunnelFile {
  file: string;
  kind: string;
  may?: string;
  name: string;
  on: boolean;
  own_password: string;
  to?: string[];
  whole?: boolean;
}

export interface TunnelSet {
  containers?: string[];
  may?: string;
  name: string;
  on: boolean;
  to?: string[];
  whole?: boolean;
}

export interface Undo {
  made: string;
  until: string;
  what: string;
  without_firmware?: boolean;
}

export interface Unit {
  address: string;
  by?: string;
  cap_mhz?: number;
  cap_watts?: number;
  celsius?: number;
  clock_mhz?: number;
  compute: boolean;
  decode_percent?: number;
  driver: string;
  encode_percent?: number;
  fan_percent?: number;
  fan_rpm?: number;
  formats: ExtraFormat[];
  held?: boolean;
  lanes?: number;
  least_clock_mhz?: number;
  least_watts?: number;
  library?: string;
  limit_watts?: number;
  memory?: number;
  memory_clock_mhz?: number;
  memory_used?: number;
  most_clock_mhz?: number;
  most_lanes?: number;
  most_pcie?: number;
  most_watts?: number;
  name: string;
  node?: string;
  parts: GraphicsPart[];
  past: CardSample[];
  pcie?: number;
  percent?: number;
  sessions?: number;
  slow_by?: string[];
  state?: string;
  top_clock_mhz?: number;
  users: ProgramsHolder[];
  usual_watts?: number;
  watts?: number;
  why?: string;
  wrong?: string;
}

export interface UnlockHelper {
  fingerprint: string;
  url: string;
}

export interface UnlockStick {
  label?: string;
  model: string;
  refuse?: string;
  serial: string;
  volume: string;
}

export interface UnlockUSB {
  stick: string;
  volume: string;
}

export interface Unlocking {
  notes?: string[];
  waiting: string[];
  ways: Way[];
}

export interface UpdateBack {
  settings: boolean;
}

export interface UpdateCopy {
  build: number;
  kernel: string;
  notes?: string;
  version: string;
}

export interface UpdateFound {
  build: number;
  bytes: number;
  kernel: string;
  notes?: string;
  version: string;
}

export interface UpdatePast {
  at: string;
  build: number;
  from?: string;
  version: string;
  what: string;
  why?: string;
}

export interface UpdateRelease {
  at: string;
  text: string;
  version: string;
}

export interface UpdateRestart {
  at: string;
}

export interface UpdateView {
  away_seconds?: number;
  busy?: string;
  confirmed: boolean;
  failed?: boolean;
  found?: UpdateFound;
  from: string;
  github: boolean;
  kept?: string;
  looked?: string;
  next?: boolean;
  other?: UpdateCopy;
  past: UpdatePast[];
  percent?: number;
  reason?: string;
  restart?: string;
  running: UpdateCopy;
  since?: string;
  slot: string;
  trial?: boolean;
  why?: string;
}

export interface UpsFound {
  driver: string;
  name: string;
}

export interface UpsOutage {
  charge_percent?: number;
  off: boolean;
  seconds: number;
  start: string;
}

export interface UpsSettings {
  after_minutes: number;
  charge_percent: number;
  cut: boolean;
  driver?: string;
  host?: string;
  minutes_left: number;
  mode: string;
  most_watts: number;
  name?: string;
  port?: number;
  share: boolean;
}

export interface UpsState {
  battery: boolean;
  charge_percent?: number;
  forced?: boolean;
  input_volts?: number;
  load_percent?: number;
  low?: boolean;
  model?: string;
  nominal_va?: number;
  nominal_watts?: number;
  output_volts?: number;
  replace?: boolean;
  seconds_left?: number;
  status: string;
  watts?: number;
}

export interface UpsTest {
  can: boolean;
  result?: string;
  running: boolean;
}

export interface UpsValue {
  key: string;
  value: string;
}

export interface UpsView {
  drivers: string[];
  ending?: string;
  found: UpsFound[];
  outages: UpsOutage[];
  settings: UpsSettings;
  since?: string;
  state?: UpsState;
  test: UpsTest;
  why?: string;
  would?: UpsWould;
}

export interface UpsWould {
  after_seconds: number;
  because: string;
  known: boolean;
}

export interface UserMore {
  name: string;
  picture?: string;
  second: boolean;
}

export interface UsersOffer {
  notes: string[];
  users: UsersUser[];
}

export interface UsersUser {
  comment: string;
  name: string;
  number: number;
  password: boolean;
  role: string;
  shares: boolean;
}

export interface VMChoices {
  draws: boolean;
  drives: VmOwnDrive[];
  hardware: string[];
  models: string[];
}

export interface VMCopy {
  name: string;
  whole?: boolean;
}

export interface VMDisc {
  file: string;
  target: string;
}

export interface VMDrivers {
  version: string;
}

export interface VMFile {
  bytes: number;
  name: string;
}

export interface VMFiles {
  files: VMFile[];
  folders: string[];
  path: string;
}

export interface VMGrow {
  gb: number;
  target: string;
}

export interface VMImport {
  from: string;
  machine: VmMachine;
}

export interface VMPlug {
  in: boolean;
  usb: string;
}

export interface VMSystems {
  systems: VmSystem[];
  templates: VmTemplate[];
}

export interface VPNSeen {
  address: string;
  containers: Record<string, string[]>;
  devices: VpnSeen[];
  dns?: string;
  home: string[];
  leaky?: string[];
  mtu?: number;
  on: boolean;
  port: number;
  public_key?: string;
  reach?: string;
  six?: string;
  trying_until?: string;
  tunnels: VpnSeenTunnel[];
  why?: string;
}

export interface VmCard {
  addresses: string[];
  mac: string;
  model: string;
  to: string;
}

export interface VmDevice {
  battery?: boolean;
  busy?: string;
  by?: string;
  class?: string;
  driver?: string;
  group?: string;
  id: string;
  kind: string;
  name: string;
  number?: string;
  virtual?: boolean;
}

export interface VmDisk {
  boot: number;
  bus: string;
  cache?: string;
  discard?: boolean;
  file: string;
  format: string;
  kind: string;
  new_gb?: number;
  serial?: string;
  ssd?: boolean;
  target?: string;
}

export interface VmDrive {
  bus: string;
  bytes?: number;
  file: string;
  format: string;
  kind: string;
  target: string;
  used_bytes?: number;
}

export interface VmDriver {
  bytes?: number;
  file?: string;
  from?: string;
  version: string;
}

export interface VmDrivers {
  here: VmDriver[];
  use?: string;
}

export interface VmFolder {
  fast: boolean;
  outside: string;
  tag: string;
}

export interface VmImage {
  bytes: number;
  file: string;
  format: string;
  packed?: string;
  used_bytes: number;
}

export interface VmKept {
  copy: string;
  file: string;
  real: string;
  size_bytes: number;
}

export interface VmLink {
  boot?: number;
  mac?: string;
  model: string;
  to: string;
}

export interface VmLoad {
  cpu_percent: number;
  given_bytes?: number;
  memory_bytes: number;
  read_bytes: number;
  read_rate: number;
  receive_rate: number;
  received_bytes: number;
  send_rate: number;
  sent_bytes: number;
  write_rate: number;
  written_bytes: number;
}

export interface VmMachine {
  chipset: string;
  clipboard?: boolean;
  comment?: string;
  cpus: number;
  disks: VmDisk[];
  emulated?: boolean;
  end?: string;
  firmware: string;
  folders: VmFolder[];
  id?: string;
  keyboard?: string;
  least_mb?: number;
  memory_mb: number;
  model?: string;
  name: string;
  networks: VmLink[];
  order: number;
  os: string;
  pci: string[];
  pinned?: string;
  qemu?: string[];
  roms?: Record<string, string>;
  screen: string;
  size?: string;
  sound: boolean;
  start: boolean;
  system?: string;
  threads?: number;
  tpm: boolean;
  usb: string[];
  usb_must?: string[];
  video: string;
  wait_seconds: number;
  web?: string;
}

export interface VmOutside {
  on: boolean;
  password: string;
  port: number;
}

export interface VmOwnDrive {
  by?: string;
  bytes: number;
  file: string;
  name: string;
}

export interface VmSeen {
  addresses_from?: string;
  agent: boolean;
  busy?: string;
  changed: boolean;
  comment?: string;
  cpus: number;
  desktop?: string;
  devices: number;
  disks: VmSpace[];
  drives: VmDrive[];
  end?: string;
  failed?: string;
  folders: string[];
  id: string;
  memory_mb: number;
  name: string;
  networks: VmCard[];
  no_save?: string;
  order: number;
  os: string;
  outside_port?: number;
  own: string[];
  pinned?: string;
  plugged: string[];
  screen: boolean;
  snapshots: number;
  start: boolean;
  state: string;
  system?: string;
  use?: VmLoad;
  wait_seconds: number;
  web?: string;
  why?: string;
}

export interface VmService {
  discs: string;
  drivers: string;
  enabled: boolean;
  end: string;
  folder: string;
  hold: boolean;
  network: string;
  pool: string;
  stop_seconds: number;
}

export interface VmSnapshot {
  alone_bytes?: number;
  bytes: number;
  calm: boolean;
  comment?: string;
  copied?: boolean;
  disks: VmKept[];
  made: string;
  name: string;
  ran: boolean;
  text?: string;
}

export interface VmSnapshots {
  busy?: string;
  error?: string;
  snapshots: VmSnapshot[];
}

export interface VmSpace {
  bytes: number;
  file: string;
  used_bytes: number;
}

export interface VmSystem {
  description: string;
  from?: string;
  group: string;
  key: string;
  name: string;
  os: string;
  ready?: boolean;
  warning?: string;
}

export interface VmTemplate {
  machine: VmMachine;
  name: string;
}

export interface VmView {
  hold?: boolean;
  libvirt?: string;
  machines: VmSeen[];
  notes: string[];
  qemu?: string;
  state: string;
  why?: string;
}

export interface VpnOutside {
  address?: string;
  fits: boolean;
  found?: string[];
  heard?: string;
  name?: string;
  six?: string;
  why?: string;
}

export interface VpnSeen {
  behind?: string[];
  endpoint?: string;
  from?: string;
  home?: boolean;
  ip: string;
  last?: string;
  may: string;
  name: string;
  off?: boolean;
  public_key: string;
  received_bytes: number;
  sent_bytes: number;
  to?: string[];
}

export interface VpnSeenTunnel {
  addresses: string[];
  allowed: string[];
  dns?: string[];
  endpoint: string;
  from?: string;
  id: string;
  kind: string;
  last?: string;
  may?: string;
  mtu?: number;
  name: string;
  network?: string;
  on: boolean;
  public_key: string;
  received_bytes: number;
  sent_bytes: number;
  subnet?: string;
  to?: string[];
  whole?: boolean;
  why?: string;
}

export interface VpnSettings {
  address: string;
  dns?: string;
  mtu?: number;
  on: boolean;
  port: number;
  reach?: string;
  six?: boolean;
}

export interface VpnTrial {
  key?: string;
  until?: string;
}

export interface Wake {
  slept_seconds: number;
  time: string;
  who?: string;
}

export interface Way {
  check_in?: CheckIn;
  error?: string;
  helper?: UnlockHelper;
  name: string;
  pin: boolean;
  usb?: UnlockUSB;
}

export interface WayLock {
  anyway: boolean;
  minutes: number;
}

export interface Which {
  name: string;
  stack: boolean;
}

export interface WidgetSeen {
  admin?: boolean;
  data?: string;
  details?: boolean;
  engine?: string;
  everyone?: boolean;
  id: string;
  kept?: boolean;
  kind: string;
  lat?: number;
  links?: HomeLink[];
  lon?: number;
  place?: string;
  public_address?: boolean;
  secret?: string;
  service?: string;
  to?: string;
  user?: string;
  weather?: boolean;
  why?: string;
  wide?: boolean;
}

export interface Work {
  disk?: string;
  done_bytes: number;
  ended?: boolean;
  errors?: number;
  paused?: boolean;
  percent: number;
  problem?: string;
  total_bytes: number;
  what: string;
}

export interface Wrong {
  differs?: string[];
  instead?: string;
  kind: string;
  name: string;
  stack: boolean;
  text?: string;
}

export interface ZFSView {
  choices: ZfsChoices;
  compressions: string[];
  datasets: ZfsDataset[];
}

export interface ZfsChoices {
  names_begin: string;
  remind_days: number;
}

export interface ZfsDataset {
  backup_of?: string;
  days_without?: number;
  encrypted?: boolean;
  free_bytes: number;
  from?: string;
  hidden?: boolean;
  key_form?: string;
  key_of?: string;
  locked?: boolean;
  name: string;
  newest?: string;
  origin?: string;
  own_bytes: number;
  ratio: string;
  remind_days?: number;
  rule?: ZfsRule;
  settings: ZfsSettings;
  share?: string;
  snapshot_bytes: number;
  snapshots: number;
  system?: boolean;
  used_bytes: number;
  volume: boolean;
  where?: string;
  why?: string;
}

export interface ZfsFolder {
  name: string;
  why?: string;
}

export interface ZfsRule {
  children: boolean;
  days: number;
  hours: number;
  months: number;
  weeks: number;
  years?: number;
}

export interface ZfsSettings {
  compression: string;
  quota_bytes: number;
  record_size_bytes: number;
}

export interface ZfsSnapshot {
  alone_bytes: number;
  auto: boolean;
  backup?: boolean;
  bytes: number;
  held?: boolean;
  made: string;
  name: string;
  ours?: boolean;
  where?: string;
}
