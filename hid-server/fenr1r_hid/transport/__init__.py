"""Transports: how report bytes reach the machine running the game."""

from .base import DeviceUnavailable, Transport, TransportError

TRANSPORTS = ("uhid", "gadget", "dryrun")


def make_transport(kind: str, devices, **kwargs) -> Transport:
    if kind == "uhid":
        from .uhid import UhidTransport as cls
    elif kind == "gadget":
        from .gadget import GadgetTransport as cls
    elif kind == "dryrun":
        from .dryrun import DryRunTransport as cls
    else:
        raise ValueError(f"unknown transport {kind!r}, pick one of {TRANSPORTS}")
    return cls(devices, **kwargs)


__all__ = ["DeviceUnavailable", "Transport", "TransportError", "TRANSPORTS",
           "make_transport"]
