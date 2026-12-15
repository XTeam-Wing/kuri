import Cocoa
import WebKit

// Run from the repository root: swift internal/gui/testdata/ui/smoke.swift
// The HTML, modules and styles are the actual app bundle. No Go process,
// HTTP server, personal settings, Keychain or filesystem fixture is needed.
let gui = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
    .deletingLastPathComponent().deletingLastPathComponent()
let fixture = gui.appendingPathComponent("testdata/ui")
let assets = gui.appendingPathComponent("assets").resolvingSymlinksInPath()
let app = NSApplication.shared
app.setActivationPolicy(.prohibited)

final class StaticBundle: NSObject, WKURLSchemeHandler {
    private let types = ["html": "text/html", "css": "text/css", "js": "text/javascript", "png": "image/png"]
    var loaded = Set<String>()

    func webView(_ webView: WKWebView, start task: WKURLSchemeTask) {
        guard let url = task.request.url, url.host == "bundle" else {
            task.didFailWithError(URLError(.unsupportedURL))
            return
        }
        let file = assets.appendingPathComponent(String(url.path.dropFirst())).resolvingSymlinksInPath()
        guard file.path.hasPrefix(assets.path + "/"), let mime = types[file.pathExtension],
              let data = try? Data(contentsOf: file) else {
            task.didFailWithError(URLError(.fileDoesNotExist))
            return
        }
        let headers = [
            "Content-Type": mime,
            "Access-Control-Allow-Origin": "*",
            "Content-Security-Policy": "default-src 'none'; connect-src 'none'; img-src kuri-test: data:; style-src kuri-test: 'unsafe-inline'; script-src kuri-test:; base-uri 'none'; form-action 'none'"
        ]
        loaded.insert(url.path)
        task.didReceive(HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: headers)!)
        task.didReceive(data)
        task.didFinish()
    }

    func webView(_ webView: WKWebView, stop task: WKURLSchemeTask) {}
}

let config = WKWebViewConfiguration()
let bundle = StaticBundle()
config.setURLSchemeHandler(bundle, forURLScheme: "kuri-test")
config.websiteDataStore = .nonPersistent()
if #available(macOS 14.0, *) { config.preferences.inactiveSchedulingPolicy = .none }
for file in ["fixture.js", "smoke.js"] {
    let script = try String(contentsOf: fixture.appendingPathComponent(file), encoding: .utf8)
    config.userContentController.addUserScript(
        WKUserScript(source: script, injectionTime: .atDocumentStart, forMainFrameOnly: true)
    )
}

let sizes = [NSSize(width: 1190, height: 808), NSSize(width: 910, height: 650)]
let view = WKWebView(frame: .init(origin: .zero, size: sizes[0]), configuration: config)
let window = NSWindow(contentRect: view.bounds, styleMask: [.borderless], backing: .buffered, defer: false)
window.contentView = view
var index = 0
var ticks = 0

func run() {
    ticks = 0
    view.setFrameSize(sizes[index])
    view.load(URLRequest(url: URL(string: "kuri-test://bundle/index.html")!))
    DispatchQueue.main.asyncAfter(deadline: .now() + 0.25, execute: poll)
}

func poll() {
    ticks += 1
    view.evaluateJavaScript("window.testResult || ''") { value, error in
        let result = value as? String ?? ""
        if result.hasPrefix("OK ") {
            print(Int(sizes[index].width), result)
            index += 1
            if index == sizes.count { exit(0) }
            return run()
        }
        if !result.isEmpty || error != nil || ticks > 120 {
            print("Failed", result, String(describing: error), bundle.loaded.sorted())
            exit(1)
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.12, execute: poll)
    }
}
run()
app.run()
