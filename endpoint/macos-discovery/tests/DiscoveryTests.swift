import Foundation

// Synthetic fixtures only. Do not link the application entry point or run the collector.
@main
enum DiscoveryTests {
    static func decode(_ text: String) -> DiscoverySummary? {
        (try? JSONDecoder().decode(DiscoverySummary.self, from: Data(text.utf8)))?.resultOnly
    }

    static func main() throws {
        for code in DiscoveryFailure.allCases {
            let input = Data((code.rawValue + "\n").utf8)
            precondition(DiscoveryFailure.parse(input) == code)
            precondition(!code.advice.isEmpty && code.advice.count <= 30)
            let record = CollectionStatus(attempt: Date(), success: nil, sourceId: 1,
                                          failed: true, summary: nil, failureCode: code)
            let stored = try JSONEncoder().encode(record)
            let reopened = try JSONDecoder().decode(CollectionStatus.self, from: stored)
            precondition(reopened.failureAdvice == code.advice)
            precondition(!String(decoding: stored, as: UTF8.self).contains(code.advice))
        }
        for input in ["", "service\nprivate-path", "credentials private-token", " receipt", "limit\n\n", "incompatible\n"] {
            let pipe = Pipe()
            let diagnostic = DiscoveryDiagnostic(pipe.fileHandleForReading)
            try pipe.fileHandleForWriting.write(contentsOf: Data(input.utf8))
            try pipe.fileHandleForWriting.close()
            precondition(diagnostic.result() == (input == "incompatible\n" ? .incompatible : .unknown))
        }
        let pipe = Pipe()
        let diagnostic = DiscoveryDiagnostic(pipe.fileHandleForReading)
        try pipe.fileHandleForWriting.write(contentsOf: Data(repeating: 97, count: 1 << 20))
        try pipe.fileHandleForWriting.close()
        precondition(diagnostic.result() == .unknown)
        let legacy = #"{"attempt":1,"sourceId":1,"failed":true}"#
        let tampered = #"{"attempt":1,"sourceId":1,"failed":true,"failureCode":"private-token"}"#
        for input in [legacy, tampered] {
            let status = try JSONDecoder().decode(CollectionStatus.self, from: Data(input.utf8))
            precondition(status.failureAdvice == DiscoveryFailure.unknown.advice)
            let stored = try JSONEncoder().encode(status)
            precondition(!String(decoding: stored, as: UTF8.self).contains("private-token"))
        }
        let success = CollectionStatus(attempt: Date(), success: Date(), sourceId: 1, failed: false,
                                       summary: nil, failureCode: .invalid)
        precondition(success.failureAdvice == nil)
        precondition(DiscoveryScope(flags: [])?.arguments == [])
        precondition(DiscoveryScope(flags: ["--assets"])?.arguments == ["-ai-discovery-assets"])
        precondition(DiscoveryScope(flags: ["--assets", "--model-settings"])?.arguments ==
                     ["-ai-discovery-assets", "-ai-discovery-model-settings"])
        precondition(DiscoveryScope(flags: ["--model-settings"]) == nil)
        precondition(DiscoveryScope(flags: ["--assets", "--unknown"]) == nil)

        let basic = #"{"version":1,"tools":["codex"],"skills":[],"processScan":"complete","skillScans":[]}"#
        precondition(decode(basic)?.tools == ["codex"] && decode(basic)?.assets == nil)
        let extended = """
        {"version":1,"tools":["ollama","trae-cn","chatgpt"],"processScan":"complete",
         "skills":[{"name":"skill-123456789abcdef0123456789abcdef0","runtime":"minimax"}],
         "skillScans":[{"runtime":"minimax","status":"complete"}],
         "assets":{"agents":[{"id":"amazon-q","source":"vscode"}],
         "scans":[{"source":"vscode","status":"partial"},{"source":"ollama","status":"unavailable"},{"source":"lmstudio","status":"complete"}],
         "models":[{"source":"lmstudio","ref":"model-123456789abcdef0123456789abcdef0","kind":"embedding",
           "format":"gguf","family":"private-fixture","path":"private-path"}]}}
        """
        let summary = decode(extended)
        precondition(summary?.assets?.scans.count == 3 && summary?.assets?.agents.first?.id == "amazon-q")
        precondition(summary?.assets?.models.first?.kind == "embedding")
        let persisted = String(decoding: try JSONEncoder().encode(summary), as: UTF8.self)
        precondition(!persisted.contains("private-") && decode(persisted)?.assets?.models.count == 1)
        let domestic = """
        {"version":1,"tools":["workbuddy","qclaw","chatglm"],"processScan":"complete",
         "skills":[],"skillScans":[],"assets":{
         "agents":[{"id":"workbuddy","source":"profile"}],
         "scans":[{"source":"profile","status":"complete"},{"source":"modelscope","status":"complete"},
                  {"source":"settings","status":"partial"}],
         "models":[{"source":"modelscope","ref":"model-123456789abcdef0123456789abcdef0",
                    "kind":"text","format":"cache","family":"DeepSeek","provider":"DashScope","agent":"kimi"},
                   {"source":"settings","ref":"model-223456789abcdef0123456789abcdef0",
                    "kind":"code","format":"config","family":"Qwen","provider":"DashScope","agent":"qwen"}]}}
        """
        let models = decode(domestic)?.assets?.models
        precondition(models?.count == 2 && models?[0].family == "DeepSeek" && models?[0].provider == nil)
        precondition(models?[1].family == "Qwen" && models?[1].provider == "DashScope")
        precondition(models?[1].displayText.contains(familyLabels["Qwen"]!) == true)
        precondition(models?[1].displayText.contains(providerLabels["DashScope"]!) == true)
        precondition(models?[0].agent == nil && models?[1].displayText.contains("Qwen Code") == true)
        let kimi = domestic.replacingOccurrences(of: "qwen", with: "kimi")
            .replacingOccurrences(of: "Qwen", with: "Kimi").replacingOccurrences(of: "DashScope", with: "Moonshot")
        let kimiDisplay = decode(kimi)?.assets?.models[1].displayText
        precondition(kimiDisplay?.contains("Kimi Code") == true && kimiDisplay?.contains(providerLabels["Moonshot"]!) == true)
        let redacted = domestic.replacingOccurrences(of: "Qwen", with: "Qwen-private-fixture")
            .replacingOccurrences(of: "DashScope", with: "private-tenant")
            .replacingOccurrences(of: "qwen", with: "private-agent")
        let filtered = decode(redacted)
        precondition(filtered?.assets?.models.count == 2 && filtered?.assets?.models[1].provider == nil)
        let safe = String(decoding: try JSONEncoder().encode(filtered), as: UTF8.self)
        precondition(!safe.contains("private-") && !safe.contains("Qwen-"))
        precondition(decode(domestic.replacingOccurrences(of: "cache", with: "config")) == nil)
        precondition(decode(domestic.replacingOccurrences(of: "workbuddy", with: "copilot")) == nil)
        for (match, replacement) in [
            ("amazon-q", "private-agent"), ("embedding", "private-text"), ("gguf", "config"),
            ("lmstudio", "private-path"), ("partial", "unavailable"),
            ("model-123456789abcdef0123456789abcdef0", "model-private"),
        ] {
            precondition(decode(extended.replacingOccurrences(of: match, with: replacement)) == nil)
        }
        print("Discovery scopes, fixed desktop labels and private result projection passed.")
    }
}
