#include <unistd.h>

#include <algorithm>
#include <memory>
#include <utility>
#include <vector>

#include <LayerShellQt/Window>
#include <QGuiApplication>
#include <QPainter>
#include <QRadialGradient>
#include <QRasterWindow>
#include <QSocketNotifier>
#include <QScreen>
#include <QSurfaceFormat>

namespace {

class RecordingDot final : public QRasterWindow {
    void paintEvent(QPaintEvent *) override {
        QPainter painter(this);
        painter.setCompositionMode(QPainter::CompositionMode_Source);
        painter.fillRect(QRect(QPoint(), size()), Qt::transparent);
        painter.setCompositionMode(QPainter::CompositionMode_SourceOver);
        painter.setRenderHint(QPainter::Antialiasing);
        painter.setPen(Qt::NoPen);

        const QPointF center(width() / 2.0, height() / 2.0);
        QRadialGradient glow(center, 16);
        glow.setColorAt(0, QColor(255, 35, 56, 190));
        glow.setColorAt(0.45, QColor(255, 35, 56, 115));
        glow.setColorAt(1, QColor(255, 35, 56, 0));
        painter.setBrush(glow);
        painter.drawEllipse(center, 16, 16);
        painter.setBrush(QColor(255, 53, 70));
        painter.drawEllipse(center, 5.5, 5.5);
    }
};

std::unique_ptr<RecordingDot> createRecordingDot(QScreen *screen) {
    auto dot = std::make_unique<RecordingDot>();
    QSurfaceFormat format;
    format.setAlphaBufferSize(8);
    dot->setFormat(format);
    dot->setFlags(Qt::FramelessWindowHint | Qt::WindowTransparentForInput |
                  Qt::WindowDoesNotAcceptFocus);
    dot->resize(36, 36);

    auto *overlay = LayerShellQt::Window::get(dot.get());
    overlay->setScope(QStringLiteral("dictate-lite-recording"));
    overlay->setScreen(screen);
    overlay->setLayer(LayerShellQt::Window::LayerOverlay);
    overlay->setAnchors({LayerShellQt::Window::AnchorBottom, LayerShellQt::Window::AnchorLeft});
    overlay->setMargins(QMargins(4, 0, 0, 4));
    overlay->setExclusiveZone(-1);
    overlay->setDesiredSize(dot->size());
    overlay->setKeyboardInteractivity(LayerShellQt::Window::KeyboardInteractivityNone);
    overlay->setActivateOnShow(false);
    dot->show();
    return dot;
}

} // namespace

int main(int argc, char *argv[]) {
    // Connect as an ordinary Wayland client, independently of KWin's Fcitx socket.
    qunsetenv("WAYLAND_SOCKET");
    qputenv("QT_QPA_PLATFORM", "wayland");
    qputenv("QT_WAYLAND_SHELL_INTEGRATION", "layer-shell");
    QGuiApplication app(argc, argv);

    std::vector<std::pair<QScreen *, std::unique_ptr<RecordingDot>>> dots;
    auto addScreen = [&dots](QScreen *screen) {
        if (!screen || std::any_of(dots.begin(), dots.end(), [screen](const auto &entry) {
                return entry.first == screen;
            })) {
            return;
        }
        dots.emplace_back(screen, createRecordingDot(screen));
    };
    QObject::connect(&app, &QGuiApplication::screenAdded, &app, addScreen);
    QObject::connect(&app, &QGuiApplication::screenRemoved, &app, [&dots](QScreen *screen) {
        std::erase_if(dots, [screen](const auto &entry) { return entry.first == screen; });
    });
    for (auto *screen : app.screens()) {
        addScreen(screen);
    }

    // The recorder owns the other end of stdin. EOF also closes the dot if it crashes.
    QSocketNotifier lifetime(STDIN_FILENO, QSocketNotifier::Read);
    QObject::connect(&lifetime, &QSocketNotifier::activated, &app, &QCoreApplication::quit);
    return app.exec();
}
