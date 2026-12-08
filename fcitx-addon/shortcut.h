#pragma once

#include <chrono>
#include <cstdint>
#include <optional>
#include <string>
#include <vector>

#include <fcitx-utils/dbus/bus.h>
#include <fcitx-utils/dbus/matchrule.h>
#include <fcitx-utils/dbus/servicewatcher.h>
#include <fcitx-utils/misc.h>

class DictationShortcut {
public:
    DictationShortcut(fcitx::dbus::Bus &bus, const char *recorder)
        : bus_(bus), recorder_(recorder), serviceWatcher_(bus) {
        ownerWatch_ = serviceWatcher_.watchService(
            service, [this](const std::string &, const std::string &, const std::string &owner) {
                setOwner(owner);
            });
    }

    ~DictationShortcut() {
        if (!owner_.empty()) {
            auto request = bus_.createMethodCall(owner_.c_str(), servicePath, serviceInterface, "setInactive");
            request << actionId;
            request.send();
        }
    }

private:
    using Clock = std::chrono::steady_clock;
    using KeySequence = fcitx::dbus::DBusStruct<std::vector<std::int32_t>>;
    static constexpr auto holdThreshold = std::chrono::milliseconds(400);
    static constexpr auto service = "org.kde.kglobalaccel";
    static constexpr auto servicePath = "/kglobalaccel";
    static constexpr auto serviceInterface = "org.kde.KGlobalAccel";
    static constexpr auto component = "local.dictatelite";
    static constexpr auto componentPath = "/component/local_dictatelite";
    static constexpr auto componentInterface = "org.kde.kglobalaccel.Component";
    static constexpr auto action = "dictate";
    static inline const std::vector<std::string> actionId{component, action, "Dictate Lite", "Tap or hold to dictate"};

    void setOwner(const std::string &owner) {
        if (pressedAt_) {
            runRecorder("shortcut-hold-release", *pressedAt_);
            pressedAt_.reset();
        }
        pressMatch_.reset();
        releaseMatch_.reset();
        registerCall_.reset();
        bindCall_.reset();
        owner_ = owner;
        if (owner_.empty()) {
            return;
        }

        pressMatch_ = bus_.addMatch(
            fcitx::dbus::MatchRule(owner_, componentPath, componentInterface, "globalShortcutPressed", {component, action}),
            [this](fcitx::dbus::Message &) {
                if (!pressedAt_) {
                    pressedAt_ = Clock::now();
                    runRecorder("shortcut-press", *pressedAt_);
                }
                return true;
            });
        releaseMatch_ = bus_.addMatch(
            fcitx::dbus::MatchRule(owner_, componentPath, componentInterface, "globalShortcutReleased", {component, action}),
            [this](fcitx::dbus::Message &) {
                if (pressedAt_ && Clock::now() - *pressedAt_ >= holdThreshold) {
                    runRecorder("shortcut-hold-release", *pressedAt_);
                }
                pressedAt_.reset();
                return true;
            });
        if (!pressMatch_ || !releaseMatch_) {
            return;
        }

        auto request = bus_.createMethodCall(owner_.c_str(), servicePath, serviceInterface, "doRegister");
        request << actionId;
        registerCall_ = request.callAsync(2000000, [this](fcitx::dbus::Message &reply) {
            if (reply.type() == fcitx::dbus::MessageType::Reply) {
                constexpr std::int32_t f9 = 0x01000038; // Qt::Key_F9
                constexpr std::uint32_t setPresent = 2;
                auto bind = bus_.createMethodCall(owner_.c_str(), servicePath, serviceInterface, "setShortcutKeys");
                bind << actionId << std::vector<KeySequence>{KeySequence(std::vector<std::int32_t>{f9, 0, 0, 0})}
                     << setPresent;
                bindCall_ = bind.callAsync(2000000, [](fcitx::dbus::Message &) { return true; });
            }
            return true;
        });
    }

    void runRecorder(const char *command, Clock::time_point pressedAt) const {
        fcitx::startProcess({recorder_, command, std::to_string(pressedAt.time_since_epoch().count())});
    }

    fcitx::dbus::Bus &bus_;
    std::string recorder_, owner_;
    std::optional<Clock::time_point> pressedAt_;
    fcitx::dbus::ServiceWatcher serviceWatcher_;
    std::unique_ptr<fcitx::dbus::Slot> pressMatch_, releaseMatch_, registerCall_, bindCall_;
    std::unique_ptr<fcitx::dbus::ServiceWatcherEntry> ownerWatch_;
};
