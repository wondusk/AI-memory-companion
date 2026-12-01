export namespace backup {
	
	export class Result {
	    path: string;
	    included_env: boolean;
	    plaintext_key: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.included_env = source["included_env"];
	        this.plaintext_key = source["plaintext_key"];
	    }
	}

}

export namespace capture {
	
	export class ExclusionRules {
	    title_keywords: string[];
	    processes: string[];
	
	    static createFrom(source: any = {}) {
	        return new ExclusionRules(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title_keywords = source["title_keywords"];
	        this.processes = source["processes"];
	    }
	}
	export class IngestResult {
	    action: string;
	    chars: number;
	    segment_id: number;
	    dropped_lines: number;
	    masked_text: string;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new IngestResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.action = source["action"];
	        this.chars = source["chars"];
	        this.segment_id = source["segment_id"];
	        this.dropped_lines = source["dropped_lines"];
	        this.masked_text = source["masked_text"];
	        this.reason = source["reason"];
	    }
	}
	export class WindowInfo {
	    hwnd: any;
	    title: string;
	    process: string;
	    x: number;
	    y: number;
	    width: number;
	    height: number;
	    minimized: boolean;
	
	    static createFrom(source: any = {}) {
	        return new WindowInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hwnd = source["hwnd"];
	        this.title = source["title"];
	        this.process = source["process"];
	        this.x = source["x"];
	        this.y = source["y"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.minimized = source["minimized"];
	    }
	}

}

export namespace docgen {
	
	export class Request {
	    kind: string;
	    requirement: string;
	    query: string;
	    node_ids: number[];
	    date_from: string;
	    date_to: string;
	    max_nodes: number;
	    max_tokens: number;
	    today: string;
	
	    static createFrom(source: any = {}) {
	        return new Request(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.requirement = source["requirement"];
	        this.query = source["query"];
	        this.node_ids = source["node_ids"];
	        this.date_from = source["date_from"];
	        this.date_to = source["date_to"];
	        this.max_nodes = source["max_nodes"];
	        this.max_tokens = source["max_tokens"];
	        this.today = source["today"];
	    }
	}
	export class Result {
	    title: string;
	    markdown: string;
	    kind: string;
	    node_ids: number[];
	    context_chars: number;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title = source["title"];
	        this.markdown = source["markdown"];
	        this.kind = source["kind"];
	        this.node_ids = source["node_ids"];
	        this.context_chars = source["context_chars"];
	    }
	}

}

export namespace graph {
	
	export class ConsolidationReport {
	    date: string;
	    mode: string;
	    segments_processed: number;
	    created: number;
	    merged: number;
	    linked: number;
	    ignored: number;
	    superseded: number;
	    node_ids: number[];
	    parts: number;
	    detail_rounds: number;
	    detail_requests: number;
	    document_id?: number;
	    overview_node_id?: number;
	    warnings: string[];
	
	    static createFrom(source: any = {}) {
	        return new ConsolidationReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.date = source["date"];
	        this.mode = source["mode"];
	        this.segments_processed = source["segments_processed"];
	        this.created = source["created"];
	        this.merged = source["merged"];
	        this.linked = source["linked"];
	        this.ignored = source["ignored"];
	        this.superseded = source["superseded"];
	        this.node_ids = source["node_ids"];
	        this.parts = source["parts"];
	        this.detail_rounds = source["detail_rounds"];
	        this.detail_requests = source["detail_requests"];
	        this.document_id = source["document_id"];
	        this.overview_node_id = source["overview_node_id"];
	        this.warnings = source["warnings"];
	    }
	}

}

export namespace handwriting {
	
	export class Options {
	    title: string;
	    markdown: string;
	    paper: string;
	    font: string;
	    date: string;
	    note: string;
	
	    static createFrom(source: any = {}) {
	        return new Options(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title = source["title"];
	        this.markdown = source["markdown"];
	        this.paper = source["paper"];
	        this.font = source["font"];
	        this.date = source["date"];
	        this.note = source["note"];
	    }
	}

}

export namespace importdoc {
	
	export class Report {
	    document_id: number;
	    title: string;
	    sha256: string;
	    chars: number;
	    status: string;
	    sections: number;
	    duplicated: boolean;
	    dry_run: boolean;
	    warning: string;
	    report?: graph.ConsolidationReport;
	
	    static createFrom(source: any = {}) {
	        return new Report(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.document_id = source["document_id"];
	        this.title = source["title"];
	        this.sha256 = source["sha256"];
	        this.chars = source["chars"];
	        this.status = source["status"];
	        this.sections = source["sections"];
	        this.duplicated = source["duplicated"];
	        this.dry_run = source["dry_run"];
	        this.warning = source["warning"];
	        this.report = this.convertValues(source["report"], graph.ConsolidationReport);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace llm {
	
	export class UsageStats {
	    calls: number;
	    input_tokens: number;
	    output_tokens: number;
	    total_tokens: number;
	    model: string;
	
	    static createFrom(source: any = {}) {
	        return new UsageStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.calls = source["calls"];
	        this.input_tokens = source["input_tokens"];
	        this.output_tokens = source["output_tokens"];
	        this.total_tokens = source["total_tokens"];
	        this.model = source["model"];
	    }
	}

}

export namespace main {
	
	export class AudioStatus {
	    running: boolean;
	    available: boolean;
	    last_text: string;
	    last_segment: number;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new AudioStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.available = source["available"];
	        this.last_text = source["last_text"];
	        this.last_segment = source["last_segment"];
	        this.error = source["error"];
	    }
	}
	export class CaptureOptions {
	    engine: string;
	    engine_dir: string;
	    interval: number;
	    dry_run: boolean;
	    no_mkldnn: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CaptureOptions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.engine = source["engine"];
	        this.engine_dir = source["engine_dir"];
	        this.interval = source["interval"];
	        this.dry_run = source["dry_run"];
	        this.no_mkldnn = source["no_mkldnn"];
	    }
	}
	export class CaptureStatus {
	    running: boolean;
	    backend: string;
	    engine: string;
	    interval: number;
	    last_status: string;
	    last_text: string;
	    last_segment: number;
	    last_captured: string;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new CaptureStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.backend = source["backend"];
	        this.engine = source["engine"];
	        this.interval = source["interval"];
	        this.last_status = source["last_status"];
	        this.last_text = source["last_text"];
	        this.last_segment = source["last_segment"];
	        this.last_captured = source["last_captured"];
	        this.error = source["error"];
	    }
	}
	export class ConfigView {
	    db_path: string;
	    model: string;
	    base_url: string;
	    has_key: boolean;
	    ocr: ocr.Info;
	    ocr_ready: boolean;
	    ocr_error: string;
	    engines_dir: string;
	    windows_ready: boolean;
	    ocr_recommend: string;
	
	    static createFrom(source: any = {}) {
	        return new ConfigView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.db_path = source["db_path"];
	        this.model = source["model"];
	        this.base_url = source["base_url"];
	        this.has_key = source["has_key"];
	        this.ocr = this.convertValues(source["ocr"], ocr.Info);
	        this.ocr_ready = source["ocr_ready"];
	        this.ocr_error = source["ocr_error"];
	        this.engines_dir = source["engines_dir"];
	        this.windows_ready = source["windows_ready"];
	        this.ocr_recommend = source["ocr_recommend"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DocumentView {
	    id: number;
	    title: string;
	    path: string;
	    date: string;
	    chars: number;
	    part_count: number;
	    status: string;
	    archived: boolean;
	    attempts: number;
	    last_error: string;
	
	    static createFrom(source: any = {}) {
	        return new DocumentView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.path = source["path"];
	        this.date = source["date"];
	        this.chars = source["chars"];
	        this.part_count = source["part_count"];
	        this.status = source["status"];
	        this.archived = source["archived"];
	        this.attempts = source["attempts"];
	        this.last_error = source["last_error"];
	    }
	}
	export class IngestResponse {
	    masked: string;
	    report?: graph.ConsolidationReport;
	    warning: string;
	
	    static createFrom(source: any = {}) {
	        return new IngestResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.masked = source["masked"];
	        this.report = this.convertValues(source["report"], graph.ConsolidationReport);
	        this.warning = source["warning"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ModelAsset {
	    kind: string;
	    name: string;
	    detail: string;
	    path: string;
	    installed: boolean;
	    ready: boolean;
	    embedded: boolean;
	    bytes: number;
	    removable: boolean;
	    note: string;
	    state: string;
	
	    static createFrom(source: any = {}) {
	        return new ModelAsset(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.name = source["name"];
	        this.detail = source["detail"];
	        this.path = source["path"];
	        this.installed = source["installed"];
	        this.ready = source["ready"];
	        this.embedded = source["embedded"];
	        this.bytes = source["bytes"];
	        this.removable = source["removable"];
	        this.note = source["note"];
	        this.state = source["state"];
	    }
	}
	export class NodeEditRequest {
	    id: number;
	    title?: string;
	    content?: string;
	    type?: string;
	    importance?: number;
	    status?: string;
	    summary?: string;
	    due_at?: string;
	
	    static createFrom(source: any = {}) {
	        return new NodeEditRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.content = source["content"];
	        this.type = source["type"];
	        this.importance = source["importance"];
	        this.status = source["status"];
	        this.summary = source["summary"];
	        this.due_at = source["due_at"];
	    }
	}
	export class RestoreResult {
	    path: string;
	    backup_path: string;
	    nodes: number;
	    warning: string;
	
	    static createFrom(source: any = {}) {
	        return new RestoreResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.backup_path = source["backup_path"];
	        this.nodes = source["nodes"];
	        this.warning = source["warning"];
	    }
	}
	export class SaveKeyRequest {
	    key: string;
	    model: string;
	    base_url: string;
	
	    static createFrom(source: any = {}) {
	        return new SaveKeyRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.model = source["model"];
	        this.base_url = source["base_url"];
	    }
	}
	export class Settings {
	    nightly_enabled: boolean;
	    nightly_time: string;
	    reminder_enabled: boolean;
	    reminder_morning: string;
	    reminder_evening: string;
	    pet_x?: number;
	    pet_y?: number;
	    todo_notify: boolean;
	    update_check: boolean;
	    last_update_check: string;
	    semantic_search: boolean;
	    theme: string;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.nightly_enabled = source["nightly_enabled"];
	        this.nightly_time = source["nightly_time"];
	        this.reminder_enabled = source["reminder_enabled"];
	        this.reminder_morning = source["reminder_morning"];
	        this.reminder_evening = source["reminder_evening"];
	        this.pet_x = source["pet_x"];
	        this.pet_y = source["pet_y"];
	        this.todo_notify = source["todo_notify"];
	        this.update_check = source["update_check"];
	        this.last_update_check = source["last_update_check"];
	        this.semantic_search = source["semantic_search"];
	        this.theme = source["theme"];
	    }
	}
	export class Stats {
	    nodes: number;
	    active: number;
	    due: number;
	    pending_segments: number;
	    pending_documents: number;
	    cards_today: number;
	    cards_tomorrow: number;
	    has_llm: boolean;
	    init_error: string;
	    db_path: string;
	    model: string;
	
	    static createFrom(source: any = {}) {
	        return new Stats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.nodes = source["nodes"];
	        this.active = source["active"];
	        this.due = source["due"];
	        this.pending_segments = source["pending_segments"];
	        this.pending_documents = source["pending_documents"];
	        this.cards_today = source["cards_today"];
	        this.cards_tomorrow = source["cards_tomorrow"];
	        this.has_llm = source["has_llm"];
	        this.init_error = source["init_error"];
	        this.db_path = source["db_path"];
	        this.model = source["model"];
	    }
	}
	export class exclusionsView {
	    path: string;
	    custom: capture.ExclusionRules;
	    defaults: capture.ExclusionRules;
	    foreground?: capture.WindowInfo;
	
	    static createFrom(source: any = {}) {
	        return new exclusionsView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.custom = this.convertValues(source["custom"], capture.ExclusionRules);
	        this.defaults = this.convertValues(source["defaults"], capture.ExclusionRules);
	        this.foreground = this.convertValues(source["foreground"], capture.WindowInfo);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class keyStorageView {
	    encrypted: boolean;
	    path: string;
	    env_has_token: boolean;
	
	    static createFrom(source: any = {}) {
	        return new keyStorageView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.encrypted = source["encrypted"];
	        this.path = source["path"];
	        this.env_has_token = source["env_has_token"];
	    }
	}
	export class reportsView {
	    rows: memory.ReportRow[];
	    stats: memory.ReportStats;
	
	    static createFrom(source: any = {}) {
	        return new reportsView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rows = this.convertValues(source["rows"], memory.ReportRow);
	        this.stats = this.convertValues(source["stats"], memory.ReportStats);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace memory {
	
	export class Message {
	    role: string;
	    content: string;
	
	    static createFrom(source: any = {}) {
	        return new Message(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.role = source["role"];
	        this.content = source["content"];
	    }
	}
	export class Proposal {
	    action: string;
	    node_id: number;
	    title: string;
	    content: string;
	    summary: string;
	    importance?: number;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new Proposal(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.action = source["action"];
	        this.node_id = source["node_id"];
	        this.title = source["title"];
	        this.content = source["content"];
	        this.summary = source["summary"];
	        this.importance = source["importance"];
	        this.reason = source["reason"];
	    }
	}
	export class Citation {
	    id: number;
	    title: string;
	
	    static createFrom(source: any = {}) {
	        return new Citation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	    }
	}
	export class ChatResult {
	    answer: string;
	    citations: Citation[];
	    proposals: Proposal[];
	    rounds: number;
	    mode: string;
	    tool_calls: string[];
	    history: Message[];
	    fallback_error: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.answer = source["answer"];
	        this.citations = this.convertValues(source["citations"], Citation);
	        this.proposals = this.convertValues(source["proposals"], Proposal);
	        this.rounds = source["rounds"];
	        this.mode = source["mode"];
	        this.tool_calls = source["tool_calls"];
	        this.history = this.convertValues(source["history"], Message);
	        this.fallback_error = source["fallback_error"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class EdgeRow {
	    src: number;
	    dst: number;
	    relation: string;
	    weight: number;
	
	    static createFrom(source: any = {}) {
	        return new EdgeRow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.src = source["src"];
	        this.dst = source["dst"];
	        this.relation = source["relation"];
	        this.weight = source["weight"];
	    }
	}
	export class GraphEdge {
	    src: number;
	    dst: number;
	    relation: string;
	    weight: number;
	
	    static createFrom(source: any = {}) {
	        return new GraphEdge(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.src = source["src"];
	        this.dst = source["dst"];
	        this.relation = source["relation"];
	        this.weight = source["weight"];
	    }
	}
	export class GraphNode {
	    id: number;
	    title: string;
	    type: string;
	    importance: number;
	    status: string;
	    degree: number;
	
	    static createFrom(source: any = {}) {
	        return new GraphNode(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.type = source["type"];
	        this.importance = source["importance"];
	        this.status = source["status"];
	        this.degree = source["degree"];
	    }
	}
	export class GraphData {
	    nodes: GraphNode[];
	    edges: GraphEdge[];
	    truncated: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GraphData(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.nodes = this.convertValues(source["nodes"], GraphNode);
	        this.edges = this.convertValues(source["edges"], GraphEdge);
	        this.truncated = source["truncated"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	
	export class NodeDetailView {
	    id: number;
	    type: string;
	    title: string;
	    summary: string;
	    content: string;
	    importance: number;
	    status: string;
	    step: number;
	    interval_days: number;
	    due_at: string;
	    last_reviewed_at: string;
	    reps: number;
	    lapses: number;
	    source_segment_ids: string;
	    edges_out: EdgeRow[];
	    edges_in: EdgeRow[];
	
	    static createFrom(source: any = {}) {
	        return new NodeDetailView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.title = source["title"];
	        this.summary = source["summary"];
	        this.content = source["content"];
	        this.importance = source["importance"];
	        this.status = source["status"];
	        this.step = source["step"];
	        this.interval_days = source["interval_days"];
	        this.due_at = source["due_at"];
	        this.last_reviewed_at = source["last_reviewed_at"];
	        this.reps = source["reps"];
	        this.lapses = source["lapses"];
	        this.source_segment_ids = source["source_segment_ids"];
	        this.edges_out = this.convertValues(source["edges_out"], EdgeRow);
	        this.edges_in = this.convertValues(source["edges_in"], EdgeRow);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class NodeEditResult {
	    node_id: number;
	    title: string;
	    content: string;
	    node_type: string;
	    importance: number;
	    status: string;
	    due_at: string;
	    changed: boolean;
	    note: string;
	    summary: string;
	
	    static createFrom(source: any = {}) {
	        return new NodeEditResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.node_id = source["node_id"];
	        this.title = source["title"];
	        this.content = source["content"];
	        this.node_type = source["node_type"];
	        this.importance = source["importance"];
	        this.status = source["status"];
	        this.due_at = source["due_at"];
	        this.changed = source["changed"];
	        this.note = source["note"];
	        this.summary = source["summary"];
	    }
	}
	export class NodeView {
	    id: number;
	    type: string;
	    title: string;
	    summary: string;
	    importance: number;
	    status: string;
	    due_at: string;
	    updated_at: string;
	
	    static createFrom(source: any = {}) {
	        return new NodeView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.title = source["title"];
	        this.summary = source["summary"];
	        this.importance = source["importance"];
	        this.status = source["status"];
	        this.due_at = source["due_at"];
	        this.updated_at = source["updated_at"];
	    }
	}
	
	export class ReportRow {
	    date: string;
	    created_at: string;
	    report: graph.ConsolidationReport;
	
	    static createFrom(source: any = {}) {
	        return new ReportRow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.date = source["date"];
	        this.created_at = source["created_at"];
	        this.report = this.convertValues(source["report"], graph.ConsolidationReport);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ReportStats {
	    days: number;
	    segments: number;
	    created: number;
	    merged: number;
	    linked: number;
	    ignored: number;
	    superseded: number;
	    warnings: number;
	
	    static createFrom(source: any = {}) {
	        return new ReportStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.days = source["days"];
	        this.segments = source["segments"];
	        this.created = source["created"];
	        this.merged = source["merged"];
	        this.linked = source["linked"];
	        this.ignored = source["ignored"];
	        this.superseded = source["superseded"];
	        this.warnings = source["warnings"];
	    }
	}

}

export namespace nightly {
	
	export class Report {
	    documents: graph.ConsolidationReport[];
	    consolidations: graph.ConsolidationReport[];
	    preparation?: scheduler.PreparationReport;
	    errors: string[];
	
	    static createFrom(source: any = {}) {
	        return new Report(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.documents = this.convertValues(source["documents"], graph.ConsolidationReport);
	        this.consolidations = this.convertValues(source["consolidations"], graph.ConsolidationReport);
	        this.preparation = this.convertValues(source["preparation"], scheduler.PreparationReport);
	        this.errors = source["errors"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace ocr {
	
	export class DeployReport {
	    engine: string;
	    source: string;
	    dest: string;
	    exe: string;
	    files: number;
	    bytes: number;
	
	    static createFrom(source: any = {}) {
	        return new DeployReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.engine = source["engine"];
	        this.source = source["source"];
	        this.dest = source["dest"];
	        this.exe = source["exe"];
	        this.files = source["files"];
	        this.bytes = source["bytes"];
	    }
	}
	export class Info {
	    engine: string;
	    engine_dir: string;
	    mkldnn?: boolean;
	    cpu_threads: number;
	
	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.engine = source["engine"];
	        this.engine_dir = source["engine_dir"];
	        this.mkldnn = source["mkldnn"];
	        this.cpu_threads = source["cpu_threads"];
	    }
	}

}

export namespace pipeline {
	
	export class BackfillResult {
	    selected: number;
	    updated: number;
	    errors: string[];
	
	    static createFrom(source: any = {}) {
	        return new BackfillResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.selected = source["selected"];
	        this.updated = source["updated"];
	        this.errors = source["errors"];
	    }
	}

}

export namespace scheduler {
	
	export class Card {
	    node_id: number;
	    type: string;
	    title: string;
	    card_type: string;
	    question: string;
	    answer: string;
	    step: number;
	    due_at: string;
	    importance: number;
	    source: string;
	
	    static createFrom(source: any = {}) {
	        return new Card(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.node_id = source["node_id"];
	        this.type = source["type"];
	        this.title = source["title"];
	        this.card_type = source["card_type"];
	        this.question = source["question"];
	        this.answer = source["answer"];
	        this.step = source["step"];
	        this.due_at = source["due_at"];
	        this.importance = source["importance"];
	        this.source = source["source"];
	    }
	}
	export class ImportanceResult {
	    node_id: number;
	    importance: number;
	    due_at: string;
	    reviewable: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ImportanceResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.node_id = source["node_id"];
	        this.importance = source["importance"];
	        this.due_at = source["due_at"];
	        this.reviewable = source["reviewable"];
	    }
	}
	export class PreparationReport {
	    review_date: string;
	    total: number;
	    llm_cards: number;
	    local_cards: number;
	    warning: string;
	
	    static createFrom(source: any = {}) {
	        return new PreparationReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.review_date = source["review_date"];
	        this.total = source["total"];
	        this.llm_cards = source["llm_cards"];
	        this.local_cards = source["local_cards"];
	        this.warning = source["warning"];
	    }
	}
	export class ReviewResult {
	    node_id: number;
	    feedback: string;
	    step_before: number;
	    step_after: number;
	    interval_days: number;
	    due_at: string;
	    reps: number;
	    lapses: number;
	
	    static createFrom(source: any = {}) {
	        return new ReviewResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.node_id = source["node_id"];
	        this.feedback = source["feedback"];
	        this.step_before = source["step_before"];
	        this.step_after = source["step_after"];
	        this.interval_days = source["interval_days"];
	        this.due_at = source["due_at"];
	        this.reps = source["reps"];
	        this.lapses = source["lapses"];
	    }
	}

}

export namespace updater {
	
	export class Release {
	    version: string;
	    tag: string;
	    notes: string;
	    page_url: string;
	    asset_name: string;
	    asset_url: string;
	    asset_size: number;
	    digest: string;
	    published_at: string;
	
	    static createFrom(source: any = {}) {
	        return new Release(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.tag = source["tag"];
	        this.notes = source["notes"];
	        this.page_url = source["page_url"];
	        this.asset_name = source["asset_name"];
	        this.asset_url = source["asset_url"];
	        this.asset_size = source["asset_size"];
	        this.digest = source["digest"];
	        this.published_at = source["published_at"];
	    }
	}

}

export namespace usage {
	
	export class Row {
	    date: string;
	    task: string;
	    model: string;
	    input: number;
	    output: number;
	    calls: number;
	
	    static createFrom(source: any = {}) {
	        return new Row(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.date = source["date"];
	        this.task = source["task"];
	        this.model = source["model"];
	        this.input = source["input"];
	        this.output = source["output"];
	        this.calls = source["calls"];
	    }
	}
	export class Day {
	    date: string;
	    input: number;
	    output: number;
	    calls: number;
	    tasks: Row[];
	
	    static createFrom(source: any = {}) {
	        return new Day(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.date = source["date"];
	        this.input = source["input"];
	        this.output = source["output"];
	        this.calls = source["calls"];
	        this.tasks = this.convertValues(source["tasks"], Row);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

