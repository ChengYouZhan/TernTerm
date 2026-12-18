export namespace adb {
	
	export class Entry {
	    name: string;
	    path: string;
	    size: number;
	    mode: string;
	    modTime: number;
	    isDir: boolean;
	    isLink: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.size = source["size"];
	        this.mode = source["mode"];
	        this.modTime = source["modTime"];
	        this.isDir = source["isDir"];
	        this.isLink = source["isLink"];
	    }
	}

}

export namespace backup {
	
	export class Summary {
	    sshCount: number;
	    favoriteCount: number;
	
	    static createFrom(source: any = {}) {
	        return new Summary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sshCount = source["sshCount"];
	        this.favoriteCount = source["favoriteCount"];
	    }
	}

}

export namespace clipath {
	
	export class Status {
	    binDir: string;
	    sourceFound: boolean;
	    installed: boolean;
	    onPath: boolean;
	    appDirOnPath: boolean;
	    canEditPath: boolean;
	    pathHint?: string;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.binDir = source["binDir"];
	        this.sourceFound = source["sourceFound"];
	        this.installed = source["installed"];
	        this.onPath = source["onPath"];
	        this.appDirOnPath = source["appDirOnPath"];
	        this.canEditPath = source["canEditPath"];
	        this.pathHint = source["pathHint"];
	    }
	}

}

export namespace config {
	
	export class ForwardRule {
	    id: string;
	    name?: string;
	    kind: string;
	    bindHost?: string;
	    bindPort: number;
	    targetHost?: string;
	    targetPort?: number;
	    autoStart?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ForwardRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.bindHost = source["bindHost"];
	        this.bindPort = source["bindPort"];
	        this.targetHost = source["targetHost"];
	        this.targetPort = source["targetPort"];
	        this.autoStart = source["autoStart"];
	    }
	}
	export class SSHProfile {
	    id: string;
	    name: string;
	    host: string;
	    port: number;
	    user: string;
	    auth: string;
	    keyPath?: string;
	    proxyCommand?: string;
	    hasPassword?: boolean;
	    group?: string;
	    tags?: string[];
	    forwards?: ForwardRule[];
	
	    static createFrom(source: any = {}) {
	        return new SSHProfile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.auth = source["auth"];
	        this.keyPath = source["keyPath"];
	        this.proxyCommand = source["proxyCommand"];
	        this.hasPassword = source["hasPassword"];
	        this.group = source["group"];
	        this.tags = source["tags"];
	        this.forwards = this.convertValues(source["forwards"], ForwardRule);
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
	export class SerialPreset {
	    baud: number;
	    dataBits: number;
	    parity: string;
	    stopBits: string;
	    enter: string;
	    dtr: boolean;
	    rts: boolean;
	    localEcho?: boolean;
	    reconnect: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SerialPreset(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.baud = source["baud"];
	        this.dataBits = source["dataBits"];
	        this.parity = source["parity"];
	        this.stopBits = source["stopBits"];
	        this.enter = source["enter"];
	        this.dtr = source["dtr"];
	        this.rts = source["rts"];
	        this.localEcho = source["localEcho"];
	        this.reconnect = source["reconnect"];
	    }
	}
	export class UIConfig {
	    fontSize?: number;
	    dockWidth?: number;
	    sidebarWidth?: number;
	    language?: string;
	    theme?: string;
	
	    static createFrom(source: any = {}) {
	        return new UIConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fontSize = source["fontSize"];
	        this.dockWidth = source["dockWidth"];
	        this.sidebarWidth = source["sidebarWidth"];
	        this.language = source["language"];
	        this.theme = source["theme"];
	    }
	}

}

export namespace device {
	
	export class Device {
	    id: string;
	    kind: string;
	    name: string;
	    state?: string;
	    props?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Device(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.name = source["name"];
	        this.state = source["state"];
	        this.props = source["props"];
	    }
	}

}

export namespace history {
	
	export class Entry {
	    cmd: string;
	    count: number;
	    last: number;
	    fav?: number;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cmd = source["cmd"];
	        this.count = source["count"];
	        this.last = source["last"];
	        this.fav = source["fav"];
	    }
	}

}

export namespace llm {
	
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
	export class ChatRequest {
	    messages: Message[];
	    temperature?: number;
	    maxTokens?: number;
	    json?: boolean;
	    think?: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.messages = this.convertValues(source["messages"], Message);
	        this.temperature = source["temperature"];
	        this.maxTokens = source["maxTokens"];
	        this.json = source["json"];
	        this.think = source["think"];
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
	
	export class Settings {
	    baseUrl: string;
	    model: string;
	    think?: string;
	    hasKey: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.baseUrl = source["baseUrl"];
	        this.model = source["model"];
	        this.think = source["think"];
	        this.hasKey = source["hasKey"];
	    }
	}

}

export namespace localshell {
	
	export class Entry {
	    name: string;
	    path: string;
	    size: number;
	    mode: string;
	    modTime: number;
	    isDir: boolean;
	    isLink: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.size = source["size"];
	        this.mode = source["mode"];
	        this.modTime = source["modTime"];
	        this.isDir = source["isDir"];
	        this.isLink = source["isLink"];
	    }
	}

}

export namespace mcp {
	
	export class ActivityEntry {
	    id: string;
	    timestamp: number;
	    agentName: string;
	    tool: string;
	    sessionId?: string;
	    target?: string;
	    command?: string;
	    sensitive: boolean;
	    status: string;
	    detail?: string;
	    userNote?: string;
	
	    static createFrom(source: any = {}) {
	        return new ActivityEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.timestamp = source["timestamp"];
	        this.agentName = source["agentName"];
	        this.tool = source["tool"];
	        this.sessionId = source["sessionId"];
	        this.target = source["target"];
	        this.command = source["command"];
	        this.sensitive = source["sensitive"];
	        this.status = source["status"];
	        this.detail = source["detail"];
	        this.userNote = source["userNote"];
	    }
	}
	export class ApprovalRequest {
	    id: string;
	    timestamp: number;
	    agentName: string;
	    tool: string;
	    sessionId?: string;
	    target?: string;
	    command?: string;
	    reason: string;
	    sensitive: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ApprovalRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.timestamp = source["timestamp"];
	        this.agentName = source["agentName"];
	        this.tool = source["tool"];
	        this.sessionId = source["sessionId"];
	        this.target = source["target"];
	        this.command = source["command"];
	        this.reason = source["reason"];
	        this.sensitive = source["sensitive"];
	    }
	}
	export class AgentSession {
	    sessionId: string;
	    kind: string;
	    title: string;
	    machine: string;
	    agentName: string;
	    openedByAgent: boolean;
	    connectedAt: number;
	    closedAt?: number;
	    active: boolean;
	    commandCount: number;
	    lastCommand?: string;
	
	    static createFrom(source: any = {}) {
	        return new AgentSession(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.kind = source["kind"];
	        this.title = source["title"];
	        this.machine = source["machine"];
	        this.agentName = source["agentName"];
	        this.openedByAgent = source["openedByAgent"];
	        this.connectedAt = source["connectedAt"];
	        this.closedAt = source["closedAt"];
	        this.active = source["active"];
	        this.commandCount = source["commandCount"];
	        this.lastCommand = source["lastCommand"];
	    }
	}
	export class ActivitySnapshot {
	    sessions: AgentSession[];
	    entries: ActivityEntry[];
	    pending: ApprovalRequest[];
	
	    static createFrom(source: any = {}) {
	        return new ActivitySnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessions = this.convertValues(source["sessions"], AgentSession);
	        this.entries = this.convertValues(source["entries"], ActivityEntry);
	        this.pending = this.convertValues(source["pending"], ApprovalRequest);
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
	
	
	export class StatusSnapshot {
	    running: boolean;
	    listenAddr: string;
	    mode: string;
	    paused: boolean;
	    token: string;
	    port: number;
	    pendingCount: number;
	    activeCount: number;
	    sensitivePatterns: string[];
	
	    static createFrom(source: any = {}) {
	        return new StatusSnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.listenAddr = source["listenAddr"];
	        this.mode = source["mode"];
	        this.paused = source["paused"];
	        this.token = source["token"];
	        this.port = source["port"];
	        this.pendingCount = source["pendingCount"];
	        this.activeCount = source["activeCount"];
	        this.sensitivePatterns = source["sensitivePatterns"];
	    }
	}

}

export namespace module {
	
	export class Info {
	    id: string;
	    name: string;
	    enabled: boolean;
	    running: boolean;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.enabled = source["enabled"];
	        this.running = source["running"];
	        this.error = source["error"];
	    }
	}

}

export namespace plugin {
	
	export class Bundle {
	    id: string;
	    name: string;
	    version: string;
	    description: string;
	    main: string;
	    style?: string;
	    permissions: string[];
	    icon?: string;
	    source: string;
	    enabled: boolean;
	    granted: string[];
	    missing?: string[];
	    error?: string;
	    script: string;
	    css: string;
	
	    static createFrom(source: any = {}) {
	        return new Bundle(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.description = source["description"];
	        this.main = source["main"];
	        this.style = source["style"];
	        this.permissions = source["permissions"];
	        this.icon = source["icon"];
	        this.source = source["source"];
	        this.enabled = source["enabled"];
	        this.granted = source["granted"];
	        this.missing = source["missing"];
	        this.error = source["error"];
	        this.script = source["script"];
	        this.css = source["css"];
	    }
	}
	export class Info {
	    id: string;
	    name: string;
	    version: string;
	    description: string;
	    main: string;
	    style?: string;
	    permissions: string[];
	    icon?: string;
	    source: string;
	    enabled: boolean;
	    granted: string[];
	    missing?: string[];
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.description = source["description"];
	        this.main = source["main"];
	        this.style = source["style"];
	        this.permissions = source["permissions"];
	        this.icon = source["icon"];
	        this.source = source["source"];
	        this.enabled = source["enabled"];
	        this.granted = source["granted"];
	        this.missing = source["missing"];
	        this.error = source["error"];
	    }
	}

}

export namespace scripts {
	
	export class RunStatus {
	    id: string;
	    script: string;
	    sessionId: string;
	    machine: string;
	    mode: string;
	    state: string;
	    started: number;
	    finished?: number;
	    error?: string;
	    logs: string[];
	
	    static createFrom(source: any = {}) {
	        return new RunStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.script = source["script"];
	        this.sessionId = source["sessionId"];
	        this.machine = source["machine"];
	        this.mode = source["mode"];
	        this.state = source["state"];
	        this.started = source["started"];
	        this.finished = source["finished"];
	        this.error = source["error"];
	        this.logs = source["logs"];
	    }
	}
	export class ScriptFile {
	    name: string;
	    path: string;
	    ext: string;
	    modTime: number;
	
	    static createFrom(source: any = {}) {
	        return new ScriptFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.ext = source["ext"];
	        this.modTime = source["modTime"];
	    }
	}

}

export namespace secrets {
	
	export class Status {
	    backend: string;
	    locked: boolean;
	    initialized: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.backend = source["backend"];
	        this.locked = source["locked"];
	        this.initialized = source["initialized"];
	    }
	}

}

export namespace serialconsole {
	
	export class Options {
	    port: string;
	    baud: number;
	    dataBits: number;
	    parity: string;
	    stopBits: string;
	    enter: string;
	    dtr: boolean;
	    rts: boolean;
	    reconnect: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Options(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.port = source["port"];
	        this.baud = source["baud"];
	        this.dataBits = source["dataBits"];
	        this.parity = source["parity"];
	        this.stopBits = source["stopBits"];
	        this.enter = source["enter"];
	        this.dtr = source["dtr"];
	        this.rts = source["rts"];
	        this.reconnect = source["reconnect"];
	    }
	}
	export class PortStatus {
	    status: string;
	    detail?: string;
	
	    static createFrom(source: any = {}) {
	        return new PortStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.detail = source["detail"];
	    }
	}

}

export namespace sessionlog {
	
	export class Status {
	    sessionId: string;
	    path: string;
	    stripAnsi: boolean;
	    timestamps: boolean;
	    bytes: number;
	    startedAt: number;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.path = source["path"];
	        this.stripAnsi = source["stripAnsi"];
	        this.timestamps = source["timestamps"];
	        this.bytes = source["bytes"];
	        this.startedAt = source["startedAt"];
	    }
	}

}

export namespace sftpfs {
	
	export class Entry {
	    name: string;
	    path: string;
	    size: number;
	    mode: string;
	    modTime: number;
	    isDir: boolean;
	    isLink: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.size = source["size"];
	        this.mode = source["mode"];
	        this.modTime = source["modTime"];
	        this.isDir = source["isDir"];
	        this.isLink = source["isLink"];
	    }
	}
	export class ExternalEdit {
	    id: string;
	    sessionId: string;
	    remotePath: string;
	    localPath: string;
	    state: string;
	    error?: string;
	    uploads: number;
	    updated: number;
	
	    static createFrom(source: any = {}) {
	        return new ExternalEdit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.sessionId = source["sessionId"];
	        this.remotePath = source["remotePath"];
	        this.localPath = source["localPath"];
	        this.state = source["state"];
	        this.error = source["error"];
	        this.uploads = source["uploads"];
	        this.updated = source["updated"];
	    }
	}

}

export namespace sshfwd {
	
	export class TunnelStatus {
	    id: string;
	    sessionId: string;
	    rule: config.ForwardRule;
	    state: string;
	    error?: string;
	    activeConns: number;
	    bytesIn: number;
	    bytesOut: number;
	
	    static createFrom(source: any = {}) {
	        return new TunnelStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.sessionId = source["sessionId"];
	        this.rule = this.convertValues(source["rule"], config.ForwardRule);
	        this.state = source["state"];
	        this.error = source["error"];
	        this.activeConns = source["activeConns"];
	        this.bytesIn = source["bytesIn"];
	        this.bytesOut = source["bytesOut"];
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

export namespace sshterm {
	
	export class HostKeyPrompt {
	    host: string;
	    keyType: string;
	    fingerprint: string;
	    changed: boolean;
	    oldFingerprints?: string[];
	
	    static createFrom(source: any = {}) {
	        return new HostKeyPrompt(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.keyType = source["keyType"];
	        this.fingerprint = source["fingerprint"];
	        this.changed = source["changed"];
	        this.oldFingerprints = source["oldFingerprints"];
	    }
	}
	export class ConnectResult {
	    session?: terminal.Info;
	    hostKey?: HostKeyPrompt;
	
	    static createFrom(source: any = {}) {
	        return new ConnectResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.session = this.convertValues(source["session"], terminal.Info);
	        this.hostKey = this.convertValues(source["hostKey"], HostKeyPrompt);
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
	
	export class Options {
	    profileId: string;
	    name?: string;
	    host: string;
	    port: number;
	    user: string;
	    auth: string;
	    password: string;
	    keyPath: string;
	    passphrase: string;
	    proxyCommand?: string;
	    acceptHostKey: string;
	    replaceHostKey: string;
	    cols: number;
	    rows: number;
	
	    static createFrom(source: any = {}) {
	        return new Options(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.profileId = source["profileId"];
	        this.name = source["name"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.auth = source["auth"];
	        this.password = source["password"];
	        this.keyPath = source["keyPath"];
	        this.passphrase = source["passphrase"];
	        this.proxyCommand = source["proxyCommand"];
	        this.acceptHostKey = source["acceptHostKey"];
	        this.replaceHostKey = source["replaceHostKey"];
	        this.cols = source["cols"];
	        this.rows = source["rows"];
	    }
	}

}

export namespace sysmon {
	
	export class DiskInfo {
	    mount: string;
	    usedBytes: number;
	    totalBytes: number;
	    pct: number;
	
	    static createFrom(source: any = {}) {
	        return new DiskInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mount = source["mount"];
	        this.usedBytes = source["usedBytes"];
	        this.totalBytes = source["totalBytes"];
	        this.pct = source["pct"];
	    }
	}
	export class TempReading {
	    label: string;
	    tempC: number;
	
	    static createFrom(source: any = {}) {
	        return new TempReading(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.label = source["label"];
	        this.tempC = source["tempC"];
	    }
	}
	export class Snapshot {
	    hostname: string;
	    distro?: string;
	    cpuCores: number;
	    cpuPct: number;
	    cpuTemp?: TempReading;
	    gpuTemp?: TempReading;
	    memUsed: number;
	    memTotal: number;
	    memPct: number;
	    netRxBps: number;
	    netTxBps: number;
	    uptimeSec: number;
	    users: number;
	    disks?: DiskInfo[];
	    sampledAt: number;
	
	    static createFrom(source: any = {}) {
	        return new Snapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hostname = source["hostname"];
	        this.distro = source["distro"];
	        this.cpuCores = source["cpuCores"];
	        this.cpuPct = source["cpuPct"];
	        this.cpuTemp = this.convertValues(source["cpuTemp"], TempReading);
	        this.gpuTemp = this.convertValues(source["gpuTemp"], TempReading);
	        this.memUsed = source["memUsed"];
	        this.memTotal = source["memTotal"];
	        this.memPct = source["memPct"];
	        this.netRxBps = source["netRxBps"];
	        this.netTxBps = source["netTxBps"];
	        this.uptimeSec = source["uptimeSec"];
	        this.users = source["users"];
	        this.disks = this.convertValues(source["disks"], DiskInfo);
	        this.sampledAt = source["sampledAt"];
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

export namespace terminal {
	
	export class Info {
	    id: string;
	    title: string;
	    kind: string;
	    machine: string;
	
	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.kind = source["kind"];
	        this.machine = source["machine"];
	    }
	}

}

export namespace textfile {
	
	export class BinaryFile {
	    path: string;
	    mime: string;
	    data: string;
	    size: number;
	
	    static createFrom(source: any = {}) {
	        return new BinaryFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.mime = source["mime"];
	        this.data = source["data"];
	        this.size = source["size"];
	    }
	}
	export class TextFile {
	    path: string;
	    content: string;
	    crlf: boolean;
	    bom: boolean;
	    size: number;
	    modTime: number;
	
	    static createFrom(source: any = {}) {
	        return new TextFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.content = source["content"];
	        this.crlf = source["crlf"];
	        this.bom = source["bom"];
	        this.size = source["size"];
	        this.modTime = source["modTime"];
	    }
	}

}

export namespace updater {
	
	export class CheckResult {
	    currentVersion: string;
	    latestVersion: string;
	    hasUpdate: boolean;
	    releaseUrl: string;
	    releaseNotes: string;
	    publishedAt: string;
	    assetName?: string;
	    assetUrl?: string;
	    assetSize?: number;
	    sha256Url?: string;
	    canAutoApply: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CheckResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.currentVersion = source["currentVersion"];
	        this.latestVersion = source["latestVersion"];
	        this.hasUpdate = source["hasUpdate"];
	        this.releaseUrl = source["releaseUrl"];
	        this.releaseNotes = source["releaseNotes"];
	        this.publishedAt = source["publishedAt"];
	        this.assetName = source["assetName"];
	        this.assetUrl = source["assetUrl"];
	        this.assetSize = source["assetSize"];
	        this.sha256Url = source["sha256Url"];
	        this.canAutoApply = source["canAutoApply"];
	    }
	}

}

export namespace version {
	
	export class Info {
	    version: string;
	    commit?: string;
	    buildTime?: string;
	    dirty?: boolean;
	    goVersion: string;
	    os: string;
	    arch: string;
	
	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.commit = source["commit"];
	        this.buildTime = source["buildTime"];
	        this.dirty = source["dirty"];
	        this.goVersion = source["goVersion"];
	        this.os = source["os"];
	        this.arch = source["arch"];
	    }
	}

}

export namespace xfer {
	
	export class Transfer {
	    id: string;
	    sessionId: string;
	    direction: string;
	    name: string;
	    src: string;
	    dst: string;
	    bytes: number;
	    total: number;
	    state: string;
	    error?: string;
	    note?: string;
	    engine: string;
	    started: number;
	    finished?: number;
	
	    static createFrom(source: any = {}) {
	        return new Transfer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.sessionId = source["sessionId"];
	        this.direction = source["direction"];
	        this.name = source["name"];
	        this.src = source["src"];
	        this.dst = source["dst"];
	        this.bytes = source["bytes"];
	        this.total = source["total"];
	        this.state = source["state"];
	        this.error = source["error"];
	        this.note = source["note"];
	        this.engine = source["engine"];
	        this.started = source["started"];
	        this.finished = source["finished"];
	    }
	}

}

