import Foundation
import Darwin

enum CoreClientError: Error, Equatable, LocalizedError, Sendable {
    case helperNotFound
    case helperIsSymlink
    case helperNotExecutable
    case untrustedHelper(String)
    case notRunning
    case helperExited(Int32)
    case invalidFrame(String)
    case frameTooLarge
    case duplicateResponse
    case writeFailed

    var errorDescription: String? {
        switch self {
        case .helperNotFound: "The bundled Monogrove helper could not be found."
        case .helperIsSymlink: "The Monogrove helper must not be a symbolic link."
        case .helperNotExecutable: "The Monogrove helper is not an executable regular file."
        case .untrustedHelper(let detail): detail
        case .notRunning: "The Monogrove helper is not running."
        case .helperExited(let status): "The Monogrove helper exited unexpectedly (status \(status))."
        case .invalidFrame(let detail): "The helper sent an invalid response: \(detail)"
        case .frameTooLarge: "The helper sent a response larger than 64 MiB."
        case .duplicateResponse: "The helper sent more than one response for a request."
        case .writeFailed: "The request could not be written to the helper."
        }
    }
}

struct DesktopEvent: Equatable, Sendable {
    let name: String
    let requestID: UUID?
    let payload: JSONValue
}

/// A serialized owner for the helper process and protocol state.
///
/// An actor is closer to a service with a private single-file work queue than
/// to an ordinary async function. Swift prevents other tasks from reading or
/// mutating these properties without crossing the actor boundary.
actor CoreClient {
    typealias EventHandler = @Sendable (DesktopEvent) async -> Void

    static let maximumIncomingFrameBytes = 64 * 1_024 * 1_024

    private struct PendingRequest {
        // This closure is the equivalent of a stored Promise resolver. The
        // checked continuation behind it must be completed exactly once.
        let epoch: UInt64
        let resolve: @Sendable (Swift.Result<Data, Error>) -> Void
    }

    private let executableURL: URL
    private let verifier: any HelperVerifying
    private let environment: [String: String]?
    private let incomingFrameLimit: Int
    private var process: Process?
    private var input: FileHandle?
    private var processEpoch: UInt64 = 0
    private var pending: [UUID: PendingRequest] = [:]
    private var completedIDs: Set<UUID> = []
    private var receiveBuffer = Data()
    private var receiveOffset = 0
    private var frameScanOffset = 0
    private var eventHandler: EventHandler?
    private var shutdownTask: Task<Void, Never>?
    private var shutdownToken: UUID?

    init(
        executableURL: URL,
        verifier: any HelperVerifying = DevelopmentHelperVerifier(),
        environment: [String: String]? = nil,
        maximumIncomingFrameBytes: Int = CoreClient.maximumIncomingFrameBytes
    ) {
        self.executableURL = executableURL
        self.verifier = verifier
        self.environment = environment
        incomingFrameLimit = maximumIncomingFrameBytes
    }

    static func production() throws -> CoreClient {
#if DEBUG
        if let testHelper = ProcessInfo.processInfo.environment["MONOGROVE_TEST_HELPER_PATH"],
           !testHelper.isEmpty {
            return CoreClient(
                executableURL: URL(fileURLWithPath: testHelper),
                verifier: DevelopmentHelperVerifier()
            )
        }
#endif
        return CoreClient(
            executableURL: try HelperLocator.bundledHelperURL(),
            verifier: HelperLocator.productionVerifier
        )
    }

    func setEventHandler(_ handler: EventHandler?) {
        eventHandler = handler
    }

    func start() async throws {
        guard process?.isRunning != true else { return }
        await awaitOutstandingShutdown()
        try validateExecutable()
        try verifier.verify(executableURL: executableURL)

        // Epochs prevent late frames from a terminated helper process from
        // resolving requests belonging to its replacement.
        processEpoch &+= 1
        let epoch = processEpoch
        receiveBuffer.removeAll(keepingCapacity: true)
        receiveOffset = 0
        frameScanOffset = 0
        completedIDs.removeAll(keepingCapacity: true)

        let standardInput = Pipe()
        let standardOutput = Pipe()
        let standardError = Pipe()
        let launched = Process()
        launched.executableURL = executableURL
        launched.arguments = ["desktop-serve", "--stdio"]
        launched.standardInput = standardInput
        launched.standardOutput = standardOutput
        launched.standardError = standardError
        if let environment {
            launched.environment = ProcessInfo.processInfo.environment.merging(environment) { _, override in override }
        }
        try launched.run()
        process = launched
        input = standardInput.fileHandleForWriting
        beginReading(standardOutput.fileHandleForReading, stderr: standardError.fileHandleForReading, epoch: epoch)
    }

    func stop() async {
        await shutDown(with: CoreClientError.notRunning)
    }

    func restart() async throws {
        await stop()
        try await start()
    }

    func request<Result: Decodable & Sendable, Params: Encodable & Sendable>(
        _ method: DesktopMethod,
        params: Params,
        requestID: UUID = UUID(),
        as resultType: Result.Type = Result.self
    ) async throws -> Result {
        if process?.isRunning != true {
            try await start()
        }

        let id = requestID
        let request = ProtocolRequest(id: id, method: method, params: try JSONValue.encode(params))
        var data = try JSONEncoder.protocolEncoder.encode(request)
        data.append(0x0A)
        let epoch = processEpoch

        if method == .load {
            return try await withTaskCancellationHandler {
                let result: Result = try await awaitResponse(id: id, data: data, epoch: epoch)
                try Task.checkCancellation()
                return result
            } onCancel: {
                Task { await self.cancelLoadRequest(requestID: id, epoch: epoch) }
            }
        }

        // Only load is cancellable in the helper protocol. A cancelled caller
        // must still observe the terminal response for mutations and other
        // non-load operations instead of silently abandoning continuing work.
        return try await awaitResponse(id: id, data: data, epoch: epoch)
    }

    private func awaitResponse<Result: Decodable & Sendable>(
        id: UUID,
        data: Data,
        epoch: UInt64
    ) async throws -> Result {
        try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Result, Error>) in
            pending[id] = PendingRequest(
                epoch: epoch,
                resolve: { resolution in
                    switch resolution {
                    case .success(let frame):
                        do {
                            continuation.resume(
                                returning: try Self.decodeTypedResponse(
                                    from: frame,
                                    expectedID: id,
                                    as: Result.self
                                )
                            )
                        } catch {
                            continuation.resume(throwing: error)
                        }
                    case .failure(let error):
                        continuation.resume(throwing: error)
                    }
                }
            )
            do {
                guard let input else { throw CoreClientError.notRunning }
                try input.write(contentsOf: data)
            } catch {
                pending.removeValue(forKey: id)
                continuation.resume(throwing: CoreClientError.writeFailed)
            }
        }
    }

    nonisolated static func decodeTypedResponse<Result: Decodable & Sendable>(
        from frame: Data,
        expectedID: UUID,
        as resultType: Result.Type = Result.self
    ) throws -> Result {
        let envelope = try JSONDecoder().decode(
            TypedResponseEnvelope<Result>.self,
            from: frame
        )
        guard envelope.id == expectedID else {
            throw CoreClientError.invalidFrame("Response ID changed while decoding.")
        }
        return envelope.result
    }

    func bootstrap() async throws -> BootstrapResponse {
        try await request(.bootstrap, params: EmptyParams())
    }

    func load(projectFilter: [String]) async throws -> Snapshot {
        try await request(.load, params: LoadParams(projectFilter: projectFilter))
    }

    func load(projectFilter: [String], requestID: UUID, force: Bool = false) async throws -> Snapshot {
        try await request(
            .load,
            params: LoadParams(projectFilter: projectFilter, force: force),
            requestID: requestID
        )
    }

    func cancelLoad(requestID: UUID) {
        cancelLoadRequest(requestID: requestID, epoch: processEpoch)
    }

    func setRoot(_ path: String) async throws -> SetRootResponse {
        try await request(.setRoot, params: SetRootParams(rootDir: path))
    }

    func checkForUpdate(currentVersion: String, currentOS: String) async throws -> AppUpdateInfo? {
        try await request(.checkForUpdate, params: CheckForUpdateParams(currentVersion: currentVersion, currentOS: currentOS))
    }

    func installCLI() async throws -> JSONValue {
        try await request(.installCLI, params: EmptyParams())
    }

    private func validateExecutable() throws {
        let values = try executableURL.resourceValues(forKeys: [.isSymbolicLinkKey, .isRegularFileKey])
        guard values.isSymbolicLink != true else { throw CoreClientError.helperIsSymlink }
        guard values.isRegularFile == true,
              FileManager.default.isExecutableFile(atPath: executableURL.path(percentEncoded: false)) else {
            throw CoreClientError.helperNotExecutable
        }
    }

    /// Starts independent pipe readers. A read callback is not a protocol
    /// message boundary: it may contain a fragment, one frame, or many frames.
    private func beginReading(_ stdout: FileHandle, stderr: FileHandle, epoch: UInt64) {
        let stdoutDescriptor = stdout.fileDescriptor
        Task.detached(priority: .userInitiated) { [weak self] in
            var buffer = [UInt8](repeating: 0, count: 64 * 1_024)
            while true {
                let count = Darwin.read(stdoutDescriptor, &buffer, buffer.count)
                if count > 0 {
                    guard let self else { return }
                    await self.consume(Data(buffer[0..<count]), epoch: epoch)
                    continue
                }
                if count == -1, errno == EINTR {
                    continue
                }
                break
            }
            await self?.stdoutEnded(epoch: epoch)
        }

        let stderrDescriptor = stderr.fileDescriptor
        Task.detached(priority: .utility) {
            var buffer = [UInt8](repeating: 0, count: 16 * 1_024)
            while true {
                let count = Darwin.read(stderrDescriptor, &buffer, buffer.count)
                if count > 0 {
                    // stderr is deliberately drained and discarded to avoid leaking diagnostics.
                    continue
                }
                if count == -1, errno == EINTR {
                    continue
                }
                break
            }
        }
    }

    private func consume(_ chunk: Data, epoch: UInt64) async {
        guard epoch == processEpoch else { return }
        receiveBuffer.append(chunk)

        while frameScanOffset < receiveBuffer.count {
            guard let newline = receiveBuffer[frameScanOffset...].firstIndex(of: 0x0A) else {
                // Resume at the first newly appended byte next time. Starting
                // every search at receiveOffset makes fragmented large frames
                // quadratic because the complete prefix is rescanned per read.
                frameScanOffset = receiveBuffer.count
                break
            }
            let frameLength = newline - receiveOffset
            guard frameLength <= incomingFrameLimit else {
                await protocolFailed(.frameTooLarge, epoch: epoch)
                return
            }
            let frameData = receiveBuffer.subdata(in: receiveOffset..<newline)
            receiveOffset = newline + 1
            frameScanOffset = receiveOffset
            guard !frameData.isEmpty else { continue }

            do {
                let decoded = try ProtocolFrame.decodeStrict(from: frameData)
                await handle(decoded, epoch: epoch)
                guard epoch == processEpoch else { return }
            } catch let error as CoreClientError {
                await protocolFailed(error, epoch: epoch)
                return
            } catch {
                await protocolFailed(.invalidFrame(error.localizedDescription), epoch: epoch)
                return
            }
        }

        let unconsumedBytes = receiveBuffer.count - receiveOffset
        if unconsumedBytes > incomingFrameLimit {
            await protocolFailed(.frameTooLarge, epoch: epoch)
            return
        }
        if receiveOffset >= 64 * 1_024, receiveOffset >= receiveBuffer.count / 2 {
            frameScanOffset -= receiveOffset
            receiveBuffer.removeSubrange(0..<receiveOffset)
            receiveOffset = 0
        }
    }

    private func handle(_ frame: ProtocolFrame, epoch: UInt64) async {
        guard epoch == processEpoch else { return }
        switch frame {
        case .event(let name, let requestID, let payload):
            if let eventHandler {
                await eventHandler(DesktopEvent(name: name, requestID: requestID, payload: payload))
            }
        case .response(let id, let frame):
            resolve(id: id, epoch: epoch, with: .success(frame))
        case .failure(let id, let error):
            resolve(id: id, epoch: epoch, with: .failure(error))
        }
    }

    private func resolve(id: UUID, epoch: UInt64, with result: Swift.Result<Data, Error>) {
        guard !completedIDs.contains(id),
              let request = pending[id],
              request.epoch == epoch else {
            return
        }
        pending.removeValue(forKey: id)
        completedIDs.insert(id)
        request.resolve(result)
    }

    private func cancelLoadRequest(requestID: UUID, epoch: UInt64) {
        guard epoch == processEpoch,
              let request = pending.removeValue(forKey: requestID) else { return }
        completedIDs.insert(requestID)
        request.resolve(.failure(CancellationError()))

        let cancel = ProtocolRequest(
            id: UUID(),
            method: .cancel,
            params: (try? JSONValue.encode(CancelParams(requestId: requestID))) ?? .object([:])
        )
        if var data = try? JSONEncoder.protocolEncoder.encode(cancel) {
            data.append(0x0A)
            try? input?.write(contentsOf: data)
        }
    }

    private func stdoutEnded(epoch: UInt64) async {
        guard epoch == processEpoch else { return }
        if receiveBuffer.count > receiveOffset {
            await protocolFailed(.invalidFrame("The helper exited in the middle of a frame."), epoch: epoch)
            return
        }
        let status: Int32
        if let process, !process.isRunning {
            status = process.terminationStatus
        } else {
            // EOF can race Foundation's process-state notification. The
            // important invariant is to fail pending requests without asking
            // terminationStatus while Process still considers the child live.
            status = -1
        }
        await shutDown(with: CoreClientError.helperExited(status))
    }

    private func protocolFailed(_ error: CoreClientError, epoch: UInt64) async {
        guard epoch == processEpoch else { return }
        await shutDown(with: error)
    }

    private func shutDown(with error: Error) async {
        if let task = shutdownTask, let token = shutdownToken {
            failAll(with: error)
            await task.value
            clearShutdownTask(if: token)
            return
        }

        processEpoch &+= 1
        input?.closeFile()
        input = nil
        let oldProcess = process
        process = nil
        receiveBuffer.removeAll(keepingCapacity: true)
        receiveOffset = 0
        frameScanOffset = 0
        failAll(with: error)

        guard let oldProcess else { return }
        let token = UUID()
        let task = Task.detached(priority: .utility) {
            await Self.awaitGracefulExit(of: oldProcess)
        }
        shutdownToken = token
        shutdownTask = task
        await task.value
        clearShutdownTask(if: token)
    }

    private func awaitOutstandingShutdown() async {
        guard let task = shutdownTask, let token = shutdownToken else { return }
        await task.value
        clearShutdownTask(if: token)
    }

    private func clearShutdownTask(if token: UUID) {
        guard shutdownToken == token else { return }
        shutdownTask = nil
        shutdownToken = nil
    }

    private nonisolated static func awaitGracefulExit(of process: Process) async {
        let clock = ContinuousClock()
        let gracefulDeadline = clock.now.advanced(by: .seconds(3))
        while process.isRunning, clock.now < gracefulDeadline {
            try? await Task.sleep(for: .milliseconds(20))
        }
        guard process.isRunning else { return }

        process.terminate()
        let terminateDeadline = clock.now.advanced(by: .seconds(1))
        while process.isRunning, clock.now < terminateDeadline {
            try? await Task.sleep(for: .milliseconds(20))
        }
        guard process.isRunning else { return }

        Darwin.kill(process.processIdentifier, SIGKILL)
        let killDeadline = clock.now.advanced(by: .seconds(1))
        while process.isRunning, clock.now < killDeadline {
            try? await Task.sleep(for: .milliseconds(20))
        }
    }

    private func failAll(with error: Error) {
        let requests = pending.values
        pending.removeAll()
        for request in requests {
            request.resolve(.failure(error))
        }
    }

}

private struct TypedResponseEnvelope<Payload: Decodable>: Decodable {
    let id: UUID
    let result: Payload
}

private extension JSONEncoder {
    static var protocolEncoder: JSONEncoder {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes]
        return encoder
    }
}
