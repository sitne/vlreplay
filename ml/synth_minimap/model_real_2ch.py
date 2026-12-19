"""2-channel team-heatmap U-Net for the v2 7ch minimap perception experiment.

Outputs (ONNX order matches ``OUTPUT_ORDER``):
    team_heatmap  [B, 2, H, W]  sigmoid; channel 0 = ATK (red ring), channel 1 = DEF (teal ring)
    view_vec      [B, 3, H, W]  raw; cos, sin, conf(=1 at alive centres)
    ring_logits   [B, 3, H, W]  raw; 0 = ATK(red), 1 = DEF(teal), 2 = spectated pale-gold ring
    spike_map     [B, 1, H, W]  sigmoid; planted Spike centre
    deathx_map    [B, 1, H, W]  sigmoid; death-X markers
    smoke_map     [B, 1, H, W]  sigmoid; smoke disc centres

The team-heatmap head replaces the old per-agent-slot 10-channel tensor.  It
is permutation-invariant: there is no slot ordering to shuffle, each peak's
team is simply its channel.  Head biases are initialised to -2.19 (prior
sigmoid ~= 0.10) for the focal-loss heatmaps.
"""

from __future__ import annotations

import torch
import torch.nn as nn
import torch.nn.functional as F

OUTPUT_ORDER = ("team_heatmap", "view_vec", "ring_logits", "spike_map", "deathx_map", "smoke_map")
TEAM_HEATMAP_CHANNELS = 2
PRIOR_BIAS = -2.19


class ConvBlock(nn.Module):
    def __init__(self, c_in: int, c_out: int) -> None:
        super().__init__()
        self.net = nn.Sequential(
            nn.Conv2d(c_in, c_out, 3, padding=1, bias=False),
            nn.BatchNorm2d(c_out),
            nn.SiLU(inplace=True),
            nn.Conv2d(c_out, c_out, 3, padding=1, bias=False),
            nn.BatchNorm2d(c_out),
            nn.SiLU(inplace=True),
        )

    def forward(self, x: torch.Tensor) -> torch.Tensor:
        return self.net(x)


class Down(nn.Module):
    def __init__(self, c_in: int, c_out: int) -> None:
        super().__init__()
        self.net = nn.Sequential(
            nn.Conv2d(c_in, c_out, 3, stride=2, padding=1, bias=False),
            nn.BatchNorm2d(c_out),
            nn.SiLU(inplace=True),
        )

    def forward(self, x: torch.Tensor) -> torch.Tensor:
        return self.net(x)


class MinimapTeamUNet(nn.Module):
    """Small fully-convolutional U-Net (4 scales / 3 downsamples at 128x128)."""

    def __init__(self, base: int = 24, levels: int = 3, prior_bias: float = PRIOR_BIAS) -> None:
        super().__init__()
        if levels not in (2, 3):
            raise ValueError("levels must be 2 or 3")
        self.levels = levels
        self.stem = ConvBlock(7, base)
        self.downs = nn.ModuleList()
        self.encs = nn.ModuleList()
        c = base
        for _ in range(levels):
            co = c * 2
            self.downs.append(Down(c, co))
            self.encs.append(ConvBlock(co, co))
            c = co
        self.mid = ConvBlock(c, c)
        self.ups = nn.ModuleList()
        cur = c
        for j in range(levels):
            skip = base * (2 ** (levels - 1 - j))
            self.ups.append(ConvBlock(cur + skip, skip))
            cur = skip
        self.head = nn.Sequential(nn.Conv2d(cur, base, 3, padding=1), nn.SiLU(inplace=True))
        self.head_team = nn.Conv2d(base, TEAM_HEATMAP_CHANNELS, 1)
        self.head_view = nn.Conv2d(base, 3, 1)
        self.head_ring = nn.Conv2d(base, 3, 1)
        self.head_spike = nn.Conv2d(base, 1, 1)
        self.head_death = nn.Conv2d(base, 1, 1)
        self.head_smoke = nn.Conv2d(base, 1, 1)
        for head in (self.head_team, self.head_spike, self.head_death, self.head_smoke):
            nn.init.constant_(head.bias, float(prior_bias))
        # zero-init the last conv of the small head so the initial output is the prior
        nn.init.zeros_(self.head[0].weight)
        nn.init.zeros_(self.head[0].bias)

    def forward(self, x: torch.Tensor) -> tuple[torch.Tensor, ...]:
        c0 = self.stem(x)
        skips: list[torch.Tensor] = []
        cur = c0
        for down, enc in zip(self.downs, self.encs):
            skips.append(cur)
            cur = enc(down(cur))
        m = self.mid(cur)
        for i, up in enumerate(self.ups):
            skip = skips[self.levels - 1 - i]
            if m.shape[-2:] != skip.shape[-2:]:
                m = F.interpolate(m, size=skip.shape[-2:], mode="nearest")
            m = up(torch.cat([m, skip], dim=1))
        f = self.head(m)
        return (
            torch.sigmoid(self.head_team(f)),
            self.head_view(f),
            self.head_ring(f),
            torch.sigmoid(self.head_spike(f)),
            torch.sigmoid(self.head_death(f)),
            torch.sigmoid(self.head_smoke(f)),
        )


def count_parameters(model: nn.Module) -> int:
    return sum(p.numel() for p in model.parameters())
