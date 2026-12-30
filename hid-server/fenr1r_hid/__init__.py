"""Game-agnostic HID input for Fenr1r."""

from .adapter import Fenr1rAdapter, run_adapter
from .controller import InputController, IntentSink
from .engine import EngineConfig
from .intents import (Hold, Intent, MoveMouse, PointTo, Press, Release,
                      ReleaseAll, Scroll, SetStick, SetTrigger,
                      intent_from_dict, type_text)
from .net import IntentServer, RemoteController
from .transport import TransportError

__version__ = "1.0.0"
__all__ = [
    "EngineConfig", "Fenr1rAdapter", "Hold", "InputController", "Intent",
    "IntentServer", "IntentSink", "MoveMouse", "PointTo", "Press", "Release",
    "ReleaseAll", "RemoteController", "Scroll", "SetStick", "SetTrigger",
    "TransportError", "intent_from_dict", "run_adapter", "type_text",
]
