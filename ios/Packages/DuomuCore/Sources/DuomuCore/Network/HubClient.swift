import Foundation

public enum HubClientError: Error, LocalizedError, Equatable, Sendable {
    case httpStatus(Int)
    case invalidJSON
    case invalidCredentials
    case unauthorizedRedirect
    case invalidResponse(String)
    case network(String)

    public var errorDescription: String? {
        switch self {
        case .httpStatus(let code): return "Hub HTTP \(code)"
        case .invalidJSON: return "Hub returned invalid JSON."
        case .invalidCredentials: return "Hub returned invalid pairing credentials."
        case .unauthorizedRedirect: return "Hub redirected to an unauthorized URL."
        case .invalidResponse(let msg): return msg
        case .network(let msg): return msg
        }
    }

    public var isUnauthorized: Bool {
        if case .httpStatus(401) = self { return true }
        return false
    }

    public var isNotFoundOrUnsupported: Bool {
        if case .httpStatus(let code) = self, code == 404 || code == 405 || code == 501 {
            return true
        }
        return false
    }

    public var isConflict: Bool {
        if case .httpStatus(409) = self { return true }
        return false
    }
}

public protocol HubTransportProtocol: AutoPickReceiptSource, Sendable {
    func pair(origin: String, code: String, deviceName: String) async throws -> HubCredentials
    func verifySession(_ credentials: HubCredentials) async throws
    func fetchDashboard(_ credentials: HubCredentials) async throws -> Dashboard
    func fetchDecisionDetail(_ credentials: HubCredentials, id: String) async throws -> [String: Any]
    func fetchPending(_ credentials: HubCredentials) async throws -> [PendingDecision]
    func submitDecision(_ credentials: HubCredentials, id: String, choice: String?, reply: String?) async throws
    func revokeDevice(_ credentials: HubCredentials) async throws
    func registerAPNs(_ credentials: HubCredentials, payload: APNsRegistrationPayload) async throws
    func unregisterAPNs(_ credentials: HubCredentials, deviceToken: String?) async throws
    func sendAPNsTest(_ credentials: HubCredentials, deviceToken: String?) async throws -> APNsTestResult
    /// Cancels a scheduled auto-pick. Throws `HubClientError.httpStatus(409)` when already settled.
    func cancelAutoPick(_ credentials: HubCredentials, id: String) async throws
}

/// URLSession redirect guard ensuring Authorization tokens never leak across origins or non-`/api/` paths.
private final class SameOriginRedirectDelegate: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        guard let originalURL = task.originalRequest?.url,
              let nextURL = request.url,
              originalURL.scheme?.lowercased() == "https",
              nextURL.scheme?.lowercased() == "https",
              originalURL.host?.lowercased() == nextURL.host?.lowercased(),
              (originalURL.port ?? 443) == (nextURL.port ?? 443),
              nextURL.user == nil,
              nextURL.password == nil,
              nextURL.path.hasPrefix("/api/")
        else {
            completionHandler(nil)
            return
        }
        if task.originalRequest?.httpMethod != "GET" && response.statusCode != 307 && response.statusCode != 308 {
            completionHandler(nil)
            return
        }
        completionHandler(request)
    }
}

private struct SendableJSONBox: @unchecked Sendable {
    let object: [String: Any]
}

private enum OptionalDetailResult: Sendable {
    case ask(String, SendableJSONBox)
    case delivery(String, SendableJSONBox)
}

public final class HubClient: HubTransportProtocol, @unchecked Sendable {
    private let redirectDelegate = SameOriginRedirectDelegate()
    private let restSession: URLSession
    private let streamSession: URLSession

    public static func isCancellationError(_ error: Error) -> Bool {
        if error is CancellationError {
            return true
        }
        if let urlError = error as? URLError, urlError.code == .cancelled {
            return true
        }
        let nsError = error as NSError
        return nsError.domain == NSURLErrorDomain && nsError.code == NSURLErrorCancelled
    }

    public init(configuration: URLSessionConfiguration? = nil) {
        let restConfig = (configuration?.copy() as? URLSessionConfiguration) ?? URLSessionConfiguration.ephemeral
        restConfig.timeoutIntervalForRequest = 20
        restConfig.timeoutIntervalForResource = 30
        restConfig.waitsForConnectivity = false
        self.restSession = URLSession(configuration: restConfig, delegate: redirectDelegate, delegateQueue: nil)

        let streamConfig = (configuration?.copy() as? URLSessionConfiguration) ?? URLSessionConfiguration.ephemeral
        streamConfig.timeoutIntervalForRequest = SSEParser.legacyIdleTimeoutSeconds
        streamConfig.timeoutIntervalForResource = 0
        streamConfig.waitsForConnectivity = false
        self.streamSession = URLSession(configuration: streamConfig, delegate: redirectDelegate, delegateQueue: nil)
    }

    public func pair(origin: String, code: String, deviceName: String) async throws -> HubCredentials {
        let cleanOrigin = try HubOrigin.canonicalOrigin(origin)
        let trimmedName = deviceName.trimmingCharacters(in: .whitespacesAndNewlines)
        let body: [String: Any] = [
            "code": code.trimmingCharacters(in: .whitespacesAndNewlines),
            "kind": "browser",
            "name": trimmedName.isEmpty ? "Duomu iOS" : trimmedName,
            "os": "ios",
            "want_token": true
        ]
        let reply = try await postJSON(origin: cleanOrigin, path: "/api/pair", token: nil, body: body)
        guard (reply["ok"] as? Bool) == true,
              let deviceId = reply["id"] as? String,
              let token = reply["token"] as? String,
              HubOrigin.isValidDeviceID(deviceId),
              HubOrigin.isValidBearerToken(token)
        else {
            throw HubClientError.invalidCredentials
        }
        let credentials = HubCredentials(
            origin: cleanOrigin,
            deviceId: deviceId,
            token: token,
            deviceName: trimmedName.isEmpty ? "Duomu iOS" : trimmedName
        )
        try await verifySession(credentials)
        return credentials
    }

    public func verifySession(_ credentials: HubCredentials) async throws {
        let reply = try await getJSON(credentials: credentials, path: "/api/session")
        guard (reply["ok"] as? Bool) == true else {
            throw HubClientError.invalidResponse("Hub did not verify the paired session.")
        }
    }

    public func fetchDashboard(_ credentials: HubCredentials) async throws -> Dashboard {
        let fetchedAt = Date()
        async let superReq = getJSON(
            credentials: credentials,
            path: "/api/super",
            query: ["workers": "summary", "entries": "0"]
        )
        async let stateReq = getJSON(credentials: credentials, path: "/api/state")
        async let tasksReq = optionalGetJSON(credentials: credentials, path: "/api/super/memory", query: ["area": "tasks"])
        let dayWindow = LocalDayWindow.current(now: fetchedAt)
        async let completedReq = optionalGetJSON(
            credentials: credentials,
            path: "/api/super/tasks/completed",
            query: ["from": dayWindow.from, "to": dayWindow.to]
        )
        async let inboxReq = optionalGetJSON(credentials: credentials, path: "/api/inbox")
        async let timersReq = optionalGetJSON(credentials: credentials, path: "/api/super/timers")

        let superView = try await superReq
        let state = try await stateReq
        let memory = try await tasksReq
        let completed = try await completedReq
        let inbox = try await inboxReq
        let timers = try await timersReq

        let baseDashboard = SnapshotProjection.project(
            superView: superView,
            state: state,
            lastGoodState: state,
            memory: memory,
            completed: completed,
            inbox: inbox,
            timers: timers,
            pendingFetchedAt: fetchedAt,
            stateFetchedAt: fetchedAt,
            tasksFetchedAt: memory != nil ? fetchedAt : nil,
            inboxFetchedAt: inbox != nil ? fetchedAt : nil,
            completedFetchedAt: completed != nil ? fetchedAt : nil,
            timersFetchedAt: timers != nil ? fetchedAt : nil,
            now: fetchedAt
        )

        // Fetch ask details for top 4 active blocked panes and delivery details for top 6 active tasks concurrently.
        try Task.checkCancellation()
        let blockedPanes = Array(baseDashboard.activeBlocked.prefix(4))
        let recentTasks = Array(
            baseDashboard.tasks
                .sorted { ($0.updatedAt ?? .distantPast) > ($1.updatedAt ?? .distantPast) }
                .prefix(6)
        )

        var asks: [String: [String: Any]] = [:]
        var deliveries: [String: [String: Any]] = [:]
        if !blockedPanes.isEmpty || !recentTasks.isEmpty {
            try await withThrowingTaskGroup(of: OptionalDetailResult?.self) { group in
                for pane in blockedPanes {
                    guard let encoded = pane.id.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) else {
                        continue
                    }
                    let paneID = pane.id
                    group.addTask {
                        guard let ask = try await self.optionalGetJSON(
                            credentials: credentials,
                            path: "/api/panes/\(encoded)/ask"
                        ) else {
                            return nil
                        }
                        return .ask(paneID, SendableJSONBox(object: ask))
                    }
                }
                for task in recentTasks {
                    let taskPath = task.path
                    group.addTask {
                        guard let delivery = try await self.optionalGetJSON(
                            credentials: credentials,
                            path: "/api/super/task/delivery",
                            query: ["path": taskPath]
                        ) else {
                            return nil
                        }
                        return .delivery(taskPath, SendableJSONBox(object: delivery))
                    }
                }
                for try await result in group {
                    switch result {
                    case .ask(let paneID, let box):
                        asks[paneID] = box.object
                    case .delivery(let taskPath, let box):
                        deliveries[taskPath] = box.object
                    case nil:
                        break
                    }
                }
            }
        }

        return SnapshotProjection.project(
            superView: superView,
            state: state,
            lastGoodState: state,
            memory: memory,
            completed: completed,
            inbox: inbox,
            timers: timers,
            asks: asks,
            deliveries: deliveries,
            pendingFetchedAt: fetchedAt,
            stateFetchedAt: fetchedAt,
            tasksFetchedAt: memory != nil ? fetchedAt : nil,
            inboxFetchedAt: inbox != nil ? fetchedAt : nil,
            completedFetchedAt: completed != nil ? fetchedAt : nil,
            timersFetchedAt: timers != nil ? fetchedAt : nil,
            asksFetchedAt: asks.isEmpty ? nil : Date(),
            now: Date()
        )
    }

    public func fetchDecisionDetail(_ credentials: HubCredentials, id: String) async throws -> [String: Any] {
        try await getJSON(credentials: credentials, path: "/api/super/decision", query: ["id": id])
    }

    public func fetchPending(_ credentials: HubCredentials) async throws -> [PendingDecision] {
        let superView = try await getJSON(
            credentials: credentials,
            path: "/api/super",
            query: ["workers": "summary", "entries": "0"]
        )
        let dashboard = SnapshotProjection.project(superView: superView, pendingFetchedAt: Date())
        return dashboard.pending
    }

    public func submitDecision(_ credentials: HubCredentials, id: String, choice: String?, reply: String?) async throws {
        var body: [String: Any] = ["id": id]
        if let reply {
            body["reply"] = reply
        } else if let choice {
            body["choice"] = choice
        }
        let result = try await postJSON(
            origin: credentials.origin,
            path: "/api/super/decide",
            token: credentials.token,
            body: body
        )
        guard (result["ok"] as? Bool) == true else {
            throw HubClientError.invalidResponse("Hub did not confirm the decision.")
        }
    }

    public func cancelAutoPick(_ credentials: HubCredentials, id: String) async throws {
        let result = try await postJSON(
            origin: credentials.origin,
            path: "/api/super/auto-pick/cancel",
            token: credentials.token,
            body: ["id": id]
        )
        // HTTP 200 is success per contract; a 200 with explicit ok:false is still a rejection.
        if let ok = result["ok"] as? Bool, !ok {
            throw HubClientError.invalidResponse("Hub did not confirm the auto-pick cancellation.")
        }
    }

    public func fetchAutoPickReceipts(
        _ credentials: HubCredentials,
        after cursor: Int?
    ) async throws -> AutoPickReceiptPage? {
        var query: [String: String] = [:]
        if let cursor {
            query["after"] = String(cursor)
        }
        do {
            let json = try await getJSON(
                credentials: credentials,
                path: "/api/super/auto-picks",
                query: query
            )
            return AutoPickReceiptPage.parse(json)
        } catch let error as HubClientError where error.isNotFoundOrUnsupported {
            // Old Hub without the receipt log: feature absent, callers degrade silently.
            return nil
        }
    }

    public func revokeDevice(_ credentials: HubCredentials) async throws {
        guard HubOrigin.isValidDeviceID(credentials.deviceId) else {
            throw HubClientError.invalidCredentials
        }
        let result = try await postJSON(
            origin: credentials.origin,
            path: "/api/devices/\(credentials.deviceId)/delete",
            token: credentials.token,
            body: [:]
        )
        guard (result["ok"] as? Bool) == true else {
            throw HubClientError.invalidResponse("Hub did not confirm unpairing.")
        }
    }

    // MARK: - APNs Remote Push & Live Activity Token Registration

    public func registerAPNs(_ credentials: HubCredentials, payload: APNsRegistrationPayload) async throws {
        let encoder = JSONEncoder()
        let encoded = try encoder.encode(payload)
        let result = try await postRawJSON(
            origin: credentials.origin,
            path: "/api/push/apns/register",
            token: credentials.token,
            bodyData: encoded
        )
        if let ok = result["ok"] as? Bool, !ok {
            let msg = (result["error"] as? String) ?? "Hub rejected APNs registration."
            throw HubClientError.invalidResponse(msg)
        }
    }

    public func unregisterAPNs(_ credentials: HubCredentials, deviceToken: String?) async throws {
        var body: [String: Any] = [:]
        if let deviceToken, !deviceToken.isEmpty {
            body["device_token"] = deviceToken
        }
        _ = try await postJSON(
            origin: credentials.origin,
            path: "/api/push/apns/unregister",
            token: credentials.token,
            body: body
        )
    }

    public func sendAPNsTest(_ credentials: HubCredentials, deviceToken: String?) async throws -> APNsTestResult {
        var body: [String: Any] = [:]
        if let deviceToken, !deviceToken.isEmpty {
            body["device_token"] = deviceToken
        }
        let result = try await postJSON(
            origin: credentials.origin,
            path: "/api/push/apns/test",
            token: credentials.token,
            body: body
        )
        let ok = (result["ok"] as? Bool) == true
        let detail = (result["error"] as? String) ?? (ok ? "Test notification dispatched." : "APNs test failed.")
        return APNsTestResult(ok: ok, detail: detail)
    }

    // MARK: - Foreground SSE Event Stream

    public func eventStream(_ credentials: HubCredentials) -> AsyncThrowingStream<HubSSEEvent, Error> {
        AsyncThrowingStream(bufferingPolicy: .bufferingNewest(32)) { continuation in
            let task = Task {
                do {
                    let req = try buildRequest(
                        origin: credentials.origin,
                        path: "/api/events",
                        token: credentials.token,
                        query: ["workers": "summary", "entries": "0"],
                        accept: "text/event-stream"
                    )
                    let (bytes, response) = try await streamSession.bytes(for: req)
                    guard let http = response as? HTTPURLResponse else {
                        throw HubClientError.invalidResponse("Non-HTTP response from Hub.")
                    }
                    guard (200...299).contains(http.statusCode) else {
                        throw HubClientError.httpStatus(http.statusCode)
                    }
                    let contentType = http.value(forHTTPHeaderField: "Content-Type")?.lowercased() ?? ""
                    guard contentType.contains("text/event-stream") else {
                        throw HubClientError.invalidResponse("Hub did not respond with an event stream.")
                    }

                    var parser = SSEParser()
                    // Read raw bytes instead of `bytes.lines`: Foundation's AsyncLineSequence skips empty lines,
                    // which are the SSE frame delimiters required to dispatch events.
                    for try await byte in bytes {
                        if Task.isCancelled { break }
                        if let event = try parser.feedByte(byte) {
                            continuation.yield(event)
                        }
                    }
                    continuation.finish()
                } catch {
                    if !Task.isCancelled && !Self.isCancellationError(error) {
                        continuation.finish(throwing: error)
                    } else {
                        continuation.finish()
                    }
                }
            }
            continuation.onTermination = { _ in
                task.cancel()
            }
        }
    }

    // MARK: - Low-level HTTP helpers

    private func optionalGetJSON(
        credentials: HubCredentials,
        path: String,
        query: [String: String] = [:]
    ) async throws -> [String: Any]? {
        do {
            return try await getJSON(credentials: credentials, path: path, query: query)
        } catch let error as HubClientError {
            if error.isUnauthorized { throw error }
            return nil
        } catch {
            if Self.isCancellationError(error) || Task.isCancelled {
                throw CancellationError()
            }
            return nil
        }
    }

    private func getJSON(
        credentials: HubCredentials,
        path: String,
        query: [String: String] = [:]
    ) async throws -> [String: Any] {
        let req = try buildRequest(
            origin: credentials.origin,
            path: path,
            token: credentials.token,
            query: query
        )
        return try await executeJSON(req)
    }

    private func postJSON(
        origin: String,
        path: String,
        token: String?,
        body: [String: Any]
    ) async throws -> [String: Any] {
        let data = try JSONSerialization.data(withJSONObject: body)
        return try await postRawJSON(origin: origin, path: path, token: token, bodyData: data)
    }

    private func postRawJSON(
        origin: String,
        path: String,
        token: String?,
        bodyData: Data
    ) async throws -> [String: Any] {
        var req = try buildRequest(origin: origin, path: path, token: token)
        req.httpMethod = "POST"
        req.setValue("application/json; charset=utf-8", forHTTPHeaderField: "Content-Type")
        req.httpBody = bodyData
        return try await executeJSON(req)
    }

    internal func buildRequest(
        origin: String,
        path: String,
        token: String?,
        query: [String: String] = [:],
        accept: String = "application/json"
    ) throws -> URLRequest {
        let cleanOrigin = try HubOrigin.canonicalOrigin(origin)
        guard path.hasPrefix("/api/"), !path.contains("..") else {
            throw HubClientError.unauthorizedRedirect
        }
        guard var components = URLComponents(string: "\(cleanOrigin)\(path)") else {
            throw HubOriginError.invalidOrigin
        }
        if !query.isEmpty {
            components.queryItems = query.keys.sorted().map { URLQueryItem(name: $0, value: query[$0]) }
            // Foundation's URLComponents leaves '+' unescaped in query items, which
            // application/x-www-form-urlencoded servers decode as space (breaking RFC3339 +08:00).
            if let encoded = components.percentEncodedQuery {
                components.percentEncodedQuery = encoded.replacingOccurrences(of: "+", with: "%2B")
            }
        }
        guard let url = components.url else {
            throw HubOriginError.invalidOrigin
        }
        var request = URLRequest(url: url)
        request.setValue(accept, forHTTPHeaderField: "Accept")
        if let token, !token.isEmpty {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        return request
    }

    private func executeJSON(_ request: URLRequest) async throws -> [String: Any] {
        let (data, response): (Data, URLResponse)
        do {
            (data, response) = try await restSession.data(for: request)
        } catch {
            if Self.isCancellationError(error) || Task.isCancelled {
                throw CancellationError()
            }
            throw HubClientError.network(error.localizedDescription)
        }
        guard let http = response as? HTTPURLResponse else {
            throw HubClientError.invalidResponse("Non-HTTP response from Hub.")
        }
        guard (200...299).contains(http.statusCode) else {
            throw HubClientError.httpStatus(http.statusCode)
        }
        guard let object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else {
            throw HubClientError.invalidJSON
        }
        return object
    }
}
