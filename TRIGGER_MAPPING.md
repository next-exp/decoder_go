# PMT and BF triggers

The trigger packet has four links with 12 slots each. Bit `12 * link + slot`
identifies a hit. `ReadTriggerFEC` keeps the compact channel code
`100 * (link + 1) + slot` in `TriggerData.TrgChannels`. The trigger FEC can
arrive first, so the writer resolves the code after the event is complete.

- If SUM is enabled on a link, slot 11 identifies its aggregate trigger.
  This takes precedence over an exact PMT electronics ID and works even
  when the card sends no waveform for slot 11.
- Otherwise an exact PMT electronics ID takes precedence over BF lookup.
- A BF slot selects ADC input `2 * slot` (LG) or `2 * slot + 1` (HG) within
  its electronics group. For example, bit 3 on BF1 selects wire 106 or 107.
  Both map to row 106 in a paired readout.
- Paired HG inputs X17 and X19 use the same wiring correction as the waveform
  decoder. X17 belongs to X18 and X19 belongs to X16. An unpaired readout
  with its own HG row keeps the selected wire ID.

The writer orders `/Trigger/events` columns by electronics ID in `no_db`
mode and by sensor ID in DB mode. Each cell is 1 if the sensor triggered,
otherwise 0. Unmapped slots do not activate neighboring sensors.

## Set SUM and BF gain selection for a run

The trigger packet omits both settings. Supply the actual register settings in
`Configuration.TriggerLinks` before opening the writer, or use `trigger_links`
in the standalone JSON configuration. Keys are zero-based TRG links 0 through
3. Omitted links default to SUM disabled and LG selection for BF slots.

For example, to enable SUM independently on NEXT100 PMT1 and PMT2 on links
0 and 1, use the following settings.

```json
{
  "trigger_links": {
    "0": {"sum": true},
    "1": {"sum": true}
  }
}
```

With the HDDEMO run 616 mapping, links 0, 1 and 2 correspond to BF1, BF2
and BF3. Link 3 is the PMT board. The following example selects HG on BF1
slots 8 and 9 and all BF2 slots, and enables SUM on BF2.

```json
{
  "trigger_links": {
    "0": {"high_gain_mask": 768},
    "1": {"high_gain_mask": 4095, "sum": true}
  }
}
```

- `sum` corresponds to register 0x10 bit 15 on either PMT or BF cards.
  It controls trigger attribution independently of waveform transmission
  (bit 14) and the existing `pmt_sum_ch` waveform setting.
- `high_gain_mask` is the low 12 bits of BF register 0x15, expressed in
  decimal. A set bit selects HG. The waveform header's HG flag describes
  the readout layout and cannot supply this mask.

Existing `Configuration.BFTriggers` and `bf_triggers` settings remain valid.
Specifying the same link in both maps is an error. Each writer snapshots
the settings at open. If the hardware settings change, use a new writer.

## Read SUM hits

When at least one link enables SUM, the first event creates `/Trigger/sum`,
an int16 dataset with one row per event and four columns in TRG link order.
For example, simultaneous SUM hits on links 0 and 1 produce `[1, 1, 0, 0]`.
Those hits leave the individual sensors unmarked in `/Trigger/events`.
Other slots can still trigger individual sensors in the same event.

The writer uses `/Trigger/sum` for both PMT and BF hits, including runs
configured through `bf_triggers`. Readers that also support older files
can fall back to `/Trigger/bf_sum` for BF hits when `/Trigger/sum` is absent.
