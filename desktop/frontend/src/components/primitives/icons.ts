/*
 * Icon language. Every concept maps to exactly one Lucide glyph, drawn at one stroke
 * weight. Components import concepts from here, never glyphs directly, so the same
 * idea never gets two pictures and one picture never means two ideas.
 */
import {
  Archive,
  ArrowDown,
  ArrowDownToDot,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ArrowUpRight,
  ArrowUpFromDot,
  AtSign,
  BadgeCheck,
  Bookmark,
  BookOpen,
  Bot,
  BotMessageSquare,
  Braces,
  Brain,
  Bug,
  BugPlay,
  Check,
  ChevronDown,
  ChevronRight,
  Circle,
  CircleAlert,
  CircleCheck,
  CircleDashed,
  CircleDot,
  CircleHelp,
  ChartGantt,
  CircleMinus,
  CirclePause,
  CircleSlash,
  CircleX,
  ClipboardList,
  CodeXml,
  Command,
  Copy,
  Cpu,
  Ellipsis,
  Eye,
  FileArchive,
  FileCode2,
  FileDiff,
  FileImage,
  FileInput,
  FileJson,
  FileMinus2,
  FilePen,
  FilePlus2,
  FileText,
  Files,
  FlaskConical,
  Folder,
  FolderOpen,
  FolderPlus,
  FolderSearch,
  GitBranch,
  GitBranchPlus,
  GitCommitHorizontal,
  GitCompareArrows,
  GitMerge,
  Globe,
  Hand,
  History,
  Image,
  Inbox,
  Info,
  Keyboard,
  KeyRound,
  Languages,
  Laptop,
  Layers,
  LayoutList,
  LayoutTemplate,
  Library,
  Link2,
  List,
  ListTodo,
  ListX,
  Lock,
  MessagesSquare,
  Minus,
  Monitor,
  Moon,
  Network,
  PanelLeft,
  PanelRight,
  Pause,
  NotebookPen,
  Paperclip,
  PencilLine,
  Pin,
  Play,
  Plug,
  Plus,
  Puzzle,
  RedoDot,
  RefreshCw,
  RotateCcw,
  Search,
  Settings2,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Square,
  SquareKanban,
  SquarePen,
  SquareTerminal,
  StepForward,
  Sun,
  TextQuote,
  Trash2,
  TriangleAlert,
  type LucideIcon,
  Undo2,
  User,
  Unplug,
  Users,
  Workflow,
  Wrench,
  X,
} from "lucide-react";

export const ICON_STROKE = 1.75;

export const Icons = {
  // navigation & chrome
  sidebar: PanelLeft,
  panel: PanelRight,
  // the two workspaces (ModeSwitch) and the IDE's activity bar views
  modeAgents: BotMessageSquare,
  modeIde: CodeXml,
  explorer: Files,
  debug: BugPlay,
  /** An editor showing one file's Git changes. */
  diff: FileDiff,
  /** Unstage (the counterpart of `plus` = stage). */
  minus: Minus,
  context: Library,
  newThread: SquarePen,
  search: Search,
  command: Command,
  settings: Settings2,
  project: Folder,
  projectOpen: FolderOpen,
  back: ArrowLeft,
  forward: ArrowRight,
  expand: ChevronRight,
  collapse: ChevronDown,
 list: List,
 graph: Network,
  /** The board layout of a list of items: columns of cards. */
  board: SquareKanban,
  more: Ellipsis,
  close: X,
  pin: Pin,
  archive: Archive,
  history: History,
  link: Link2,

  // composer & grant
  send: ArrowUp,
  stop: Square,
  reference: AtSign,
  model: Cpu,
  effort: Brain,
  /** Auto effort: the level is judged per turn. */
  autoEffort: Sparkles,
  permission: ShieldCheck,
  permissionFull: ShieldAlert,
  readOnly: Eye,
  discussion: MessagesSquare,
  /** All Sessions: every session of the project, filed by phase. */
  sessions: LayoutList,
  proposal: ClipboardList,
  /** An execution task: work in its own worktree. */
  task: GitBranchPlus,
  inbox: Inbox,

  // runtime & worktree
  local: Laptop,
  worktree: GitBranch,
  commit: GitCommitHorizontal,
  changes: GitCompareArrows,
  /** A session's execution record: runs, model requests and tool calls on a time axis (Timeline view). */
  timeline: ChartGantt,
  apply: GitMerge,
  revert: Undo2,
  retry: RotateCcw,
  delete: Trash2,
  /** Empties a record shown in a pane (the Debug Console), unlike delete, which removes a thing. */
  clearLog: ListX,
  /** Commits ahead of the base / uncommitted edits, in compact counters. */
  ahead: ArrowUpRight,
  dirty: PencilLine,

  // tool activity
  read: FileText,
  edit: FilePen,
  create: FilePlus2,
  remove: FileMinus2,
  file: FileCode2,
  /** An editor selection excerpt in the composer (⌘L, DT-D12). */
  quote: TextQuote,
  shell: SquareTerminal,
  subagent: Bot,
  /** The agent profile catalog: named presets of Ask/Agent behavior. */
  agents: Users,
  mcp: Plug,
  /** A language server (LSP): the IDE status bar's item (DT-01e). */
  lsp: Braces,
  /** An in-process plugin (ADR-0012): its catalog and enablement. */
  plugin: Puzzle,
  /** A plugin's import entry (manifest icon name "import"). */
  import: FileInput,
  skill: BookOpen,
  /** A compiled-in specialist the user may copy into the catalog. */
  preset: LayoutTemplate,
  tool: Wrench,
  /** A notebook: the session's multi-language execution document. */
  notebook: NotebookPen,
  /** Running a cell or a notebook. */
  run: Play,
  plan: ListTodo,
  workflow: Workflow,
  /** An evaluator check (tests, vet): the runtime's evidence. */
  checkRun: FlaskConical,
  window: Layers,

  // run states
  failed: CircleAlert,
  interrupted: CirclePause,
  idle: CircleDashed,
  gate: Hand,
  /** A run held at a boundary by a pause command (Hub), as opposed to an interrupted run. */
  paused: Pause,
  /** Advance a paused run (or program) by one unit and stop again. */
  step: StepForward,
  /** A program's step over, into and out of the current line (Run and Debug). */
  stepOver: RedoDot,
  stepInto: ArrowDownToDot,
  stepOut: ArrowUpFromDot,
  /** A debug session whose adapter went away (lost). */
  disconnected: Unplug,
  /** A debug session stopped where it needs the person (Focus Pulse). */
  breakpoint: Bug,
  checkmark: Check,
  copy: Copy,

  // resolution
  open: Circle,
  review: CircleDot,
  done: CircleCheck,
  dropped: CircleSlash,

  // a delivery condition's conclusion (met is `done`); the word is always written beside it
  unmet: CircleX,
  unknown: CircleHelp,
  notApplicable: CircleMinus,

  // context provenance
  note: Bookmark,
  human: User,
  verified: BadgeCheck,
  stale: TriangleAlert,

  // settings
  about: Info,
  keyboard: Keyboard,
  key: KeyRound,
  lock: Lock,
  vision: Image,
  tune: SlidersHorizontal,
  light: Sun,
  dark: Moon,
  system: Monitor,
  language: Languages,
  refresh: RefreshCw,
  // a setting's scope: global configuration shared with the CLI (this Mac is `local`, the project is `project`)
  global: Globe,
  // file tree (Files pane)
  folder: Folder,
  folderOpen: FolderOpen,
  symlink: Link2,
  fileText: FileText,
  fileData: FileJson,
  fileImage: FileImage,
  fileArchive: FileArchive,
  reveal: FolderSearch,

  // composer attachments (ConversationSlice)
  attach: Paperclip,
  addFile: FilePlus2,
  addFolder: FolderPlus,
  // extension panes (ExtensionsSlice)
  plus: Plus,
  /** Reordering an ordered list (an agent's model candidates). */
  moveUp: ArrowUp,
  moveDown: ArrowDown,
} satisfies Record<string, LucideIcon>;

export type IconName = keyof typeof Icons;
