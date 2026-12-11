"use client";

/**
 * New Scan modal (docs/05 §2 scan/NewScanModal): batch seed URLs + crawl
 * mode / page cap / delay / filter settings. Field names map 1:1 to the frozen
 * ScanConfig (docs/03 §1). The job name is synthesized by the backend (B24) —
 * there is intentionally no name input here.
 */
import { useState } from "react";
import { PlayIcon } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import type { CrawlMode, ScanConfig } from "@/lib/types";
import {
  DEFAULT_SCAN_CONFIG,
  defaultCrawlWorkers,
  parseIgnoreHosts,
  parseSeedUrls,
} from "@/lib/scan-config";
import { useScanStore } from "@/store/useScanStore";

const MODE_OPTIONS: { value: CrawlMode; label: string; hint: string }[] = [
  {
    value: "FAST_HTTP",
    label: "Fast HTTP",
    hint: "net/http + goquery — fastest, misses JS-rendered links.",
  },
  {
    value: "JS_RENDER",
    label: "JS Render",
    hint: "Headless Chrome/Edge — sees Next.js/React pages.",
  },
  {
    value: "HYBRID",
    label: "Hybrid",
    hint: "Fast first; re-render with JS when a page looks client-rendered.",
  },
];

export function NewScanModal() {
  const open = useScanStore((s) => s.newScanOpen);
  const setOpen = useScanStore((s) => s.setNewScanOpen);
  const startScan = useScanStore((s) => s.startScan);
  const startingScan = useScanStore((s) => s.startingScan);

  const [seedsText, setSeedsText] = useState("");
  const [mode, setMode] = useState<CrawlMode>(DEFAULT_SCAN_CONFIG.mode);
  const [maxPages, setMaxPages] = useState(DEFAULT_SCAN_CONFIG.maxPagesPerSite);
  const [crawlWorkers, setCrawlWorkers] = useState(
    DEFAULT_SCAN_CONFIG.crawlWorkers,
  );
  const [checkWorkers, setCheckWorkers] = useState(
    DEFAULT_SCAN_CONFIG.checkWorkers,
  );
  const [minDelay, setMinDelay] = useState(DEFAULT_SCAN_CONFIG.minDelayMs);
  const [maxDelay, setMaxDelay] = useState(DEFAULT_SCAN_CONFIG.maxDelayMs);
  const [jsWait, setJsWait] = useState(DEFAULT_SCAN_CONFIG.jsRenderWaitMs);
  const [useSitemap, setUseSitemap] = useState(true);
  const [autoScroll, setAutoScroll] = useState(true);
  const [checkHttpStatus, setCheckHttpStatus] = useState(true);
  const [checkWhois, setCheckWhois] = useState(true);
  const [checkWayback, setCheckWayback] = useState(true);
  const [excludeSocial, setExcludeSocial] = useState(true);
  const [ignoreText, setIgnoreText] = useState("");
  const [submitted, setSubmitted] = useState(false);

  const seeds = parseSeedUrls(seedsText);
  const seedsInvalid = submitted && seeds.length === 0;
  const delayInvalid = minDelay > maxDelay;
  const modeHint = MODE_OPTIONS.find((m) => m.value === mode)?.hint ?? "";

  function handleModeChange(value: CrawlMode) {
    setMode(value);
    setCrawlWorkers(defaultCrawlWorkers(value));
  }

  function handleSubmit() {
    setSubmitted(true);
    if (seeds.length === 0 || delayInvalid) return;
    const cfg: ScanConfig = {
      seedUrls: seeds,
      mode,
      maxPagesPerSite: Math.max(1, maxPages),
      crawlWorkers: Math.max(1, crawlWorkers),
      checkWorkers: Math.max(1, checkWorkers),
      minDelayMs: Math.max(0, minDelay),
      maxDelayMs: Math.max(minDelay, maxDelay),
      jsRenderWaitMs: Math.max(0, jsWait),
      autoScroll,
      useSitemap,
      checkHttpStatus,
      checkWhois,
      checkWayback,
      excludeSocial,
      customIgnoreHosts: parseIgnoreHosts(ignoreText),
    };
    void startScan(cfg);
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>New Scan</DialogTitle>
          <DialogDescription>
            Paste seed sites, pick a crawl mode, and hunt outbound links, broken
            404s and expired domains.
          </DialogDescription>
        </DialogHeader>
        <div className="max-h-[65vh] overflow-y-auto pr-1">
          <FieldGroup>
            <Field data-invalid={seedsInvalid || undefined}>
              <FieldLabel htmlFor="seed-urls">Seed URLs</FieldLabel>
              <Textarea
                id="seed-urls"
                rows={4}
                placeholder={"https://www.example.co.th/\nhttps://blog.example.com/"}
                value={seedsText}
                onChange={(e) => setSeedsText(e.target.value)}
                aria-invalid={seedsInvalid || undefined}
              />
              {seedsInvalid ? (
                <FieldError>
                  Enter at least one http(s) URL, one per line.
                </FieldError>
              ) : (
                <FieldDescription>
                  One URL per line. Each seed is crawled up to the page cap
                  below.
                </FieldDescription>
              )}
            </Field>

            <Field>
              <FieldLabel htmlFor="crawl-mode">Crawl mode</FieldLabel>
              <Select value={mode} onValueChange={handleModeChange}>
                <SelectTrigger id="crawl-mode" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {MODE_OPTIONS.map((option) => (
                      <SelectItem key={option.value} value={option.value}>
                        {option.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
              <FieldDescription>{modeHint}</FieldDescription>
            </Field>

            <FieldGroup className="grid grid-cols-2 gap-4">
              <Field>
                <FieldLabel htmlFor="max-pages">Max pages / site</FieldLabel>
                <Input
                  id="max-pages"
                  type="number"
                  min={1}
                  value={maxPages}
                  onChange={(e) => setMaxPages(Number(e.target.value))}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="js-wait">JS render wait (ms)</FieldLabel>
                <Input
                  id="js-wait"
                  type="number"
                  min={0}
                  step={100}
                  value={jsWait}
                  onChange={(e) => setJsWait(Number(e.target.value))}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="crawl-workers">Crawl workers</FieldLabel>
                <Input
                  id="crawl-workers"
                  type="number"
                  min={1}
                  value={crawlWorkers}
                  onChange={(e) => setCrawlWorkers(Number(e.target.value))}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="check-workers">Check workers</FieldLabel>
                <Input
                  id="check-workers"
                  type="number"
                  min={1}
                  value={checkWorkers}
                  onChange={(e) => setCheckWorkers(Number(e.target.value))}
                />
              </Field>
              <Field data-invalid={delayInvalid || undefined}>
                <FieldLabel htmlFor="min-delay">Min delay (ms)</FieldLabel>
                <Input
                  id="min-delay"
                  type="number"
                  min={0}
                  step={50}
                  value={minDelay}
                  onChange={(e) => setMinDelay(Number(e.target.value))}
                  aria-invalid={delayInvalid || undefined}
                />
              </Field>
              <Field data-invalid={delayInvalid || undefined}>
                <FieldLabel htmlFor="max-delay">Max delay (ms)</FieldLabel>
                <Input
                  id="max-delay"
                  type="number"
                  min={0}
                  step={50}
                  value={maxDelay}
                  onChange={(e) => setMaxDelay(Number(e.target.value))}
                  aria-invalid={delayInvalid || undefined}
                />
                {delayInvalid && (
                  <FieldError>Max delay must be ≥ min delay.</FieldError>
                )}
              </Field>
            </FieldGroup>

            <FieldSet>
              <FieldLegend variant="label">Checks &amp; filters</FieldLegend>
              <FieldGroup className="gap-3">
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel htmlFor="use-sitemap">
                      Discover via sitemap.xml
                    </FieldLabel>
                    <FieldDescription>
                      robots.txt → sitemap before DOM crawling.
                    </FieldDescription>
                  </FieldContent>
                  <Switch
                    id="use-sitemap"
                    checked={useSitemap}
                    onCheckedChange={setUseSitemap}
                  />
                </Field>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel htmlFor="auto-scroll">
                      Auto-scroll in JS mode
                    </FieldLabel>
                    <FieldDescription>
                      Trigger lazy-loaded links while rendering.
                    </FieldDescription>
                  </FieldContent>
                  <Switch
                    id="auto-scroll"
                    checked={autoScroll}
                    onCheckedChange={setAutoScroll}
                  />
                </Field>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel htmlFor="check-http">
                      Check HTTP status
                    </FieldLabel>
                    <FieldDescription>
                      Classify 200 / 404 / WAF / timeout per target URL.
                    </FieldDescription>
                  </FieldContent>
                  <Switch
                    id="check-http"
                    checked={checkHttpStatus}
                    onCheckedChange={setCheckHttpStatus}
                  />
                </Field>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel htmlFor="check-whois">
                      Check domain availability
                    </FieldLabel>
                    <FieldDescription>
                      RDAP / WHOIS for dead domains (.th uses THNIC).
                    </FieldDescription>
                  </FieldContent>
                  <Switch
                    id="check-whois"
                    checked={checkWhois}
                    onCheckedChange={setCheckWhois}
                  />
                </Field>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel htmlFor="check-wayback">
                      Check Wayback history
                    </FieldLabel>
                    <FieldDescription>
                      First-seen date + snapshot months for expired domains.
                    </FieldDescription>
                  </FieldContent>
                  <Switch
                    id="check-wayback"
                    checked={checkWayback}
                    onCheckedChange={setCheckWayback}
                  />
                </Field>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel htmlFor="exclude-social">
                      Exclude social networks
                    </FieldLabel>
                    <FieldDescription>
                      Skip facebook / x / instagram / line etc.
                    </FieldDescription>
                  </FieldContent>
                  <Switch
                    id="exclude-social"
                    checked={excludeSocial}
                    onCheckedChange={setExcludeSocial}
                  />
                </Field>
              </FieldGroup>
            </FieldSet>

            <Field>
              <FieldLabel htmlFor="ignore-hosts">Custom ignore hosts</FieldLabel>
              <Textarea
                id="ignore-hosts"
                rows={2}
                placeholder={"shopee.co.th, lazada.co.th"}
                value={ignoreText}
                onChange={(e) => setIgnoreText(e.target.value)}
              />
              <FieldDescription>
                Extra hosts to skip, separated by commas or newlines.
              </FieldDescription>
            </Field>
          </FieldGroup>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button
            disabled={startingScan || delayInvalid}
            onClick={handleSubmit}
          >
            {startingScan ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <PlayIcon data-icon="inline-start" />
            )}
            Start Scan
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}