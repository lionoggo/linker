import AVFoundation
import SwiftUI
import UIKit

/// Scans a QR code with the camera: a subscription address (the desktop
/// shows one for each subscription) or share links. Only text that could
/// be either is handed on; anything else says so and scanning goes on.
/// Without camera access it says how to allow it, with a Settings link.
struct ScanQRView: View {
    /// Called once, with the scanned text, just before the view closes.
    let onScan: (String) -> Void

    init(onScan: @escaping (String) -> Void) {
        self.onScan = onScan
    }

    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @Environment(\.linkerAccent) private var accent
    @State private var access = AVCaptureDevice.authorizationStatus(for: .video)
    /// The last code that was neither a subscription nor a share link.
    @State private var rejected: String?
    @State private var done = false

    private let hasCamera = AVCaptureDevice.default(for: .video) != nil

    var body: some View {
        ZStack {
            if !hasCamera {
                message(icon: "camera", title: Words.ui("phone.noCamera"), detail: nil, settings: false)
            } else {
                switch access {
                case .authorized: camera
                case .notDetermined: Palette.bg.ignoresSafeArea().overlay(ProgressView())
                default:
                    message(icon: "camera.fill",
                            title: Words.ui("phone.cameraOff"),
                            detail: Words.ui("phone.cameraOffBody"),
                            settings: true)
                }
            }
        }
        .overlay(alignment: .topTrailing) { closeButton }
        .task {
            guard hasCamera, access == .notDetermined else { return }
            let granted = await AVCaptureDevice.requestAccess(for: .video)
            access = granted ? .authorized : .denied
        }
        .sensoryFeedback(.success, trigger: done) { _, new in new }
        .sensoryFeedback(.error, trigger: rejected) { _, new in new != nil }
    }

    // MARK: Camera

    private var camera: some View {
        ZStack {
            QRCameraView { handle($0) }
                .ignoresSafeArea()
            // Dims all but the viewfinder.
            ZStack {
                Color.black.opacity(0.5)
                RoundedRectangle(cornerRadius: 28, style: .continuous)
                    .frame(width: 250, height: 250)
                    .blendMode(.destinationOut)
            }
            .compositingGroup()
            .ignoresSafeArea()
            .allowsHitTesting(false)
            RoundedRectangle(cornerRadius: 28, style: .continuous)
                .strokeBorder(done ? accent.color : Color.white.opacity(0.9), lineWidth: 3)
                .frame(width: 250, height: 250)
                .allowsHitTesting(false)
            VStack(spacing: Space.s) {
                Text(Words.ui("phone.scanQR"))
                    .font(.lkHeadline)
                    .foregroundStyle(.white)
                    .padding(.top, Space.l)
                Spacer()
                Text(rejected == nil
                    ? Words.ui("phone.scanHint")
                    : Words.ui("phone.scanNoLink"))
                    .font(.lkBody)
                    .multilineTextAlignment(.center)
                    .foregroundStyle(rejected == nil ? Color.white : Palette.bad)
                    .padding(.horizontal, Space.l)
                    .padding(.vertical, Space.m)
                    .background(Color.black.opacity(0.55), in: RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
                    .padding(.horizontal, Space.xxl)
                    .padding(.bottom, Space.xxl)
                    .animation(.easeOut(duration: 0.2), value: rejected)
            }
        }
        .environment(\.colorScheme, .dark)
    }

    private func handle(_ code: String) {
        guard !done else { return }
        let text = code.trimmingCharacters(in: .whitespacesAndNewlines)
        guard Self.usable(text) else {
            if rejected != text { rejected = text }
            return
        }
        done = true
        Task { @MainActor in
            // A moment for the viewfinder to show the code was taken.
            try? await Task.sleep(for: .milliseconds(250))
            dismiss()
            onScan(text)
        }
    }

    /// A subscription address, or text with share links (vless://, ss://,
    /// ...); Linker checks the links when they are imported.
    static func usable(_ text: String) -> Bool {
        AppModel.subscriptionURL(text) != nil || text.range(of: #"^[a-z][a-z0-9+.-]*://"#, options: [.regularExpression, .caseInsensitive]) != nil
    }

    // MARK: No camera

    private func message(icon: String, title: String, detail: String?, settings: Bool) -> some View {
        VStack(spacing: Space.l) {
            Image(systemName: icon)
                .font(.system(size: 34, weight: .medium))
                .foregroundStyle(accent.ink)
                .frame(width: 76, height: 76)
                .background(accent.color.opacity(0.14), in: Circle())
            VStack(spacing: Space.s) {
                Text(title).font(.lkTitle).foregroundStyle(Palette.fg)
                if let detail {
                    Text(detail).font(.lkBody).foregroundStyle(Palette.muted)
                }
            }
            .multilineTextAlignment(.center)
            if settings, let url = URL(string: UIApplication.openSettingsURLString) {
                Button {
                    openURL(url)
                } label: {
                    Label(Words.ui("phone.openSettings"), systemImage: "gear")
                }
                .buttonStyle(PrimaryButtonStyle())
                .fixedSize()
                .padding(.top, Space.s)
            }
        }
        .padding(Space.xxl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Palette.bg.ignoresSafeArea())
        // Back from Settings with access allowed: the camera starts.
        .onReceive(NotificationCenter.default.publisher(for: UIApplication.didBecomeActiveNotification)) { _ in
            access = AVCaptureDevice.authorizationStatus(for: .video)
        }
    }

    private var closeButton: some View {
        Button {
            dismiss()
        } label: {
            Image(systemName: "xmark")
                .font(.body.weight(.semibold))
                .foregroundStyle(access == .authorized && hasCamera ? Color.white : Palette.fg)
                .frame(width: 36, height: 36)
                .background(access == .authorized && hasCamera ? AnyShapeStyle(Color.black.opacity(0.45)) : AnyShapeStyle(Palette.fg.opacity(0.08)), in: Circle())
                .frame(minWidth: 44, minHeight: 44)
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .padding(.trailing, Space.m)
        .padding(.top, Space.xs)
        .accessibilityLabel(Text(Words.ui("phone.cancel")))
    }
}

/// The camera preview, reporting each QR code it reads.
private struct QRCameraView: UIViewControllerRepresentable {
    let onCode: (String) -> Void

    func makeUIViewController(context: Context) -> QRScannerController {
        let c = QRScannerController()
        c.onCode = onCode
        return c
    }

    func updateUIViewController(_ c: QRScannerController, context: Context) {
        c.onCode = onCode
    }
}

/// An AVCaptureSession with a QR metadata output and a full-screen preview.
final class QRScannerController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
    var onCode: ((String) -> Void)?

    private let session = AVCaptureSession()
    private var preview: AVCaptureVideoPreviewLayer?
    /// startRunning and stopRunning block: kept off the main thread.
    private let queue = DispatchQueue(label: "dev.linker.ios.qr")

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        guard let device = AVCaptureDevice.default(for: .video),
              let input = try? AVCaptureDeviceInput(device: device),
              session.canAddInput(input) else { return }
        session.addInput(input)
        let output = AVCaptureMetadataOutput()
        guard session.canAddOutput(output) else { return }
        session.addOutput(output)
        output.setMetadataObjectsDelegate(self, queue: .main)
        if output.availableMetadataObjectTypes.contains(.qr) {
            output.metadataObjectTypes = [.qr]
        }
        let layer = AVCaptureVideoPreviewLayer(session: session)
        layer.videoGravity = .resizeAspectFill
        view.layer.addSublayer(layer)
        preview = layer
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        preview?.frame = view.bounds
    }

    override func viewWillAppear(_ animated: Bool) {
        super.viewWillAppear(animated)
        let session = self.session
        queue.async {
            if !session.isRunning { session.startRunning() }
        }
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        let session = self.session
        queue.async {
            if session.isRunning { session.stopRunning() }
        }
    }

    // Delivered on the main queue (setMetadataObjectsDelegate above).
    func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput metadataObjects: [AVMetadataObject], from connection: AVCaptureConnection) {
        guard let code = metadataObjects.compactMap({ $0 as? AVMetadataMachineReadableCodeObject }).first?.stringValue else { return }
        onCode?(code)
    }
}
