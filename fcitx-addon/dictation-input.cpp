#include <algorithm>
#include <array>
#include <cstdint>
#include <cstdlib>
#include <memory>
#include <stdexcept>
#include <string>
#include <string_view>

#include <dbus_public.h>
#include <fcitx-utils/capabilityflags.h>
#include <fcitx-utils/dbus/objectvtable.h>
#include <fcitx/addonfactory.h>
#include <fcitx/addonmanager.h>
#include <fcitx/inputcontextmanager.h>
#include <fcitx/instance.h>
#include <fcitx/surroundingtext.h>

#include "shortcut.h"

namespace {

class DictationInput final
    : public fcitx::AddonInstance,
      public fcitx::dbus::ObjectVTable<DictationInput> {
public:
    explicit DictationInput(fcitx::Instance *instance) : instance_(instance) {
        auto markTargetInvalid = [this](fcitx::Event &) {
            invalidateTarget(TargetInvalidation::FocusLost);
        };
        focusIn_ = instance_->watchEvent(fcitx::EventType::InputContextFocusIn,
                                        fcitx::EventWatcherPhase::PreInputMethod,
                                        markTargetInvalid);
        focusOut_ = instance_->watchEvent(fcitx::EventType::InputContextFocusOut,
                                         fcitx::EventWatcherPhase::PreInputMethod,
                                         markTargetInvalid);
        // Wayland may reuse an input context when the caret moves within a window.
        constexpr std::array contextChanges{
            fcitx::EventType::InputContextReset,
            fcitx::EventType::InputContextSurroundingTextUpdated,
            fcitx::EventType::InputContextCursorRectChanged,
            fcitx::EventType::InputContextCapabilityChanged,
        };
        for (std::size_t i = 0; i < contextChanges.size(); ++i) {
            contextChanges_[i] = instance_->watchEvent(
                contextChanges[i], fcitx::EventWatcherPhase::PreInputMethod,
                [this](fcitx::Event &event) {
                    const auto &contextEvent = static_cast<fcitx::InputContextEvent &>(event);
                    const auto *input = contextEvent.inputContext();
                    if (target_.empty() || input->uuid() != targetContext_) {
                        return;
                    }
                    // A frontend can resend its input state without editing the field.
                    if (event.type() == fcitx::EventType::InputContextSurroundingTextUpdated &&
                        surroundingTextUnchanged(input->surroundingText())) {
                        return;
                    }
                    invalidateTarget(TargetInvalidation::Changed);
                });
        }
        auto *dbus = instance_->addonManager().addon("dbus", true);
        auto *bus = dbus ? dbus->call<fcitx::IDBusModule::bus>() : nullptr;
        if (!bus || !bus->addObjectVTable("/groq_dictate", "local.GroqDictate.Input1", *this)) {
            throw std::runtime_error("Could not register the Groq Dictate input bridge");
        }
        if (const auto *recorder = std::getenv("DICTATE_LITE_RECORDER"); recorder && *recorder) {
            shortcut_ = std::make_unique<DictationShortcut>(*bus, recorder);
        }
    }

private:
    enum class TargetInvalidation { None, FocusLost, Changed };

    void clearTarget() {
        target_.clear();
        targetSurrounding_.invalidate();
        targetInvalidation_ = TargetInvalidation::None;
    }

    void invalidateTarget(TargetInvalidation reason) {
        if (target_.empty()) {
            return;
        }
        if (reason == TargetInvalidation::FocusLost ||
            targetInvalidation_ == TargetInvalidation::None) {
            targetInvalidation_ = reason;
        }
        targetSurrounding_.invalidate();
    }

    bool surroundingTextUnchanged(const fcitx::SurroundingText &current) const {
        const bool valid = current.isValid();
        return valid == targetSurrounding_.isValid() &&
               (!valid || (current.cursor() == targetSurrounding_.cursor() &&
                           current.anchor() == targetSurrounding_.anchor() &&
                           current.text() == targetSurrounding_.text()));
    }

    fcitx::InputContext *focusedInput() {
        auto *input = instance_->inputContextManager().lastFocusedInputContext();
        if (!input || !input->hasFocus()) {
            return nullptr;
        }
        const auto capabilities = input->capabilityFlags();
        if (capabilities.testAny(fcitx::CapabilityFlag::PasswordOrSensitive) ||
            capabilities.test(fcitx::CapabilityFlag::Disable)) {
            return nullptr;
        }
        return input;
    }

    std::string captureTarget() {
        clearTarget();
        auto *input = focusedInput();
        if (!input) {
            return {};
        }
        targetContext_ = input->uuid();
        targetSurrounding_ = input->surroundingText();
        target_ = std::to_string(++sequence_) + "-";
        constexpr char hex[] = "0123456789abcdef";
        for (const auto value : targetContext_) {
            const auto byte = static_cast<unsigned char>(value);
            target_ += hex[byte >> 4];
            target_ += hex[byte & 15];
        }
        return target_;
    }

    std::string commitText(const std::string &target, const std::string &text) {
        if (target_.empty() || target != target_) {
            return "The original input target changed. Start dictation again in the desired field.";
        }
        if (targetInvalidation_ == TargetInvalidation::FocusLost) {
            clearTarget();
            return "input-target-lost";
        }
        if (targetInvalidation_ == TargetInvalidation::Changed) {
            clearTarget();
            return "The original input target changed. Start dictation again in the desired field.";
        }

        auto *input = focusedInput();
        if (!input || input->uuid() != targetContext_) {
            clearTarget();
            return "input-target-lost";
        }

        if (text.empty() || std::any_of(text.begin(), text.end(), [](unsigned char byte) {
                return (byte < 32 && byte != '\n') || byte == 127;
            })) {
            return "The transcript contains unsupported control characters or is empty.";
        }
        const auto capabilities = input->capabilityFlags();
        std::string_view program = input->program();
        if (const auto slash = program.find_last_of('/'); slash != std::string_view::npos) {
            program.remove_prefix(slash + 1);
        }
        program = program.substr(0, program.find(':'));
        const bool isKonsole = program == "konsole" || program == "org.kde.konsole" ||
                               program == "org.kde.konsole.desktop";
        if (text.find('\n') != std::string::npos &&
            (program.empty() || isKonsole || capabilities.test(fcitx::CapabilityFlag::Terminal) ||
             !capabilities.test(fcitx::CapabilityFlag::Multiline))) {
            return "This input field requires a single-line transcript.";
        }

        clearTarget();
        input->commitString(text);
        return {};
    }

    FCITX_OBJECT_VTABLE_METHOD(captureTarget, "CaptureTarget", "", "s");
    FCITX_OBJECT_VTABLE_METHOD(commitText, "CommitText", "ss", "s");

    fcitx::Instance *instance_;
    fcitx::ICUUID targetContext_{};
    std::string target_;
    fcitx::SurroundingText targetSurrounding_;
    TargetInvalidation targetInvalidation_ = TargetInvalidation::None;
    std::uint64_t sequence_ = 0;
    std::unique_ptr<fcitx::HandlerTableEntry<fcitx::EventHandler>> focusIn_;
    std::unique_ptr<fcitx::HandlerTableEntry<fcitx::EventHandler>> focusOut_;
    std::array<std::unique_ptr<fcitx::HandlerTableEntry<fcitx::EventHandler>>, 4> contextChanges_;
    std::unique_ptr<DictationShortcut> shortcut_;
};

class DictationInputFactory final : public fcitx::AddonFactory {
public:
    fcitx::AddonInstance *create(fcitx::AddonManager *manager) override {
        return new DictationInput(manager->instance());
    }
};

} // namespace

FCITX_ADDON_FACTORY(DictationInputFactory)
