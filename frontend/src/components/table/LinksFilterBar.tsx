"use client";

/**
 * Filter bar (docs/05 §2 table/LinksFilterBar): search, Status / Availability /
 * Placement / Dofollow filters and the Recheck Selected action. All filtering
 * is server-side — changing a filter re-queries page 1 via QueryLinks.
 */
import { useEffect, useRef, useState } from "react";
import { RefreshCwIcon, SearchIcon } from "lucide-react";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Label } from "@/components/ui/label";
import { useScanStore } from "@/store/useScanStore";

const ALL = "ALL";

const STATUS_OPTIONS = [
  { value: "PENDING", label: "Pending" },
  { value: "ACTIVE_200", label: "Active 200" },
  { value: "REDIRECT", label: "Redirect" },
  { value: "BROKEN_404", label: "Broken 404" },
  { value: "BLOCKED_WAF", label: "Blocked WAF" },
  { value: "SERVER_5XX", label: "Server 5xx" },
  { value: "TIMEOUT", label: "Timeout" },
  { value: "DEAD_DOMAIN", label: "Dead Domain" },
];

const AVAILABILITY_OPTIONS = [
  { value: "UNCHECKED", label: "Unchecked" },
  { value: "TAKEN", label: "Taken" },
  { value: "AVAILABLE", label: "Available" },
  { value: "MANUAL_CHECK", label: "Manual Check" },
  { value: "ERROR", label: "Error" },
];

const PLACEMENT_OPTIONS = [
  { value: "CONTENT", label: "Content" },
  { value: "BOILERPLATE", label: "Boilerplate" },
];

const LINK_TYPE_OPTIONS = [
  { value: "dofollow", label: "Dofollow" },
  { value: "nofollow", label: "Nofollow" },
];

function FilterSelect({
  ariaLabel,
  allLabel,
  value,
  options,
  onChange,
  className,
}: {
  ariaLabel: string;
  allLabel: string;
  value: string;
  options: { value: string; label: string }[];
  onChange: (value: string) => void;
  className?: string;
}) {
  return (
    <Select
      value={value || ALL}
      onValueChange={(v) => onChange(v === ALL ? "" : v)}
    >
      <SelectTrigger aria-label={ariaLabel} className={className}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          <SelectItem value={ALL}>{allLabel}</SelectItem>
          {options.map((option) => (
            <SelectItem key={option.value} value={option.value}>
              {option.label}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}

export function LinksFilterBar() {
  const filters = useScanStore((s) => s.filters);
  const setFilter = useScanStore((s) => s.setFilter);
  const resetFilters = useScanStore((s) => s.resetFilters);
  const selectedIds = useScanStore((s) => s.selectedIds);
  const recheckSelected = useScanStore((s) => s.recheckSelected);
  const rechecking = useScanStore((s) => s.rechecking);
  const activeJobId = useScanStore((s) => s.activeJobId);
  const excludeParked = useScanStore((s) => s.excludeParked);
  const toggleExcludeParked = useScanStore((s) => s.toggleExcludeParked);

  // Debounced search: typing stays local, the store re-queries after 300 ms.
  // lastPushed distinguishes our own pushes from external changes (Reset),
  // so the store→local sync never clobbers in-flight typing.
  const [searchText, setSearchText] = useState(filters.search);
  const lastPushed = useRef(filters.search);
  useEffect(() => {
    if (filters.search !== lastPushed.current) {
      lastPushed.current = filters.search;
      setSearchText(filters.search);
    }
  }, [filters.search]);
  useEffect(() => {
    const timer = setTimeout(() => {
      if (searchText !== filters.search) {
        lastPushed.current = searchText;
        setFilter({ search: searchText });
      }
    }, 300);
    return () => clearTimeout(timer);
  }, [searchText, filters.search, setFilter]);

  const hasFilters =
    filters.search !== "" ||
    filters.status !== "" ||
    filters.domainAvailability !== "" ||
    filters.placement !== "" ||
    filters.linkType !== "" ||
    filters.preset !== "";

  return (
    <div className="flex flex-wrap items-center gap-2">
      <InputGroup className="w-64">
        <InputGroupAddon align="inline-start">
          <SearchIcon />
        </InputGroupAddon>
        <InputGroupInput
          placeholder="Search URL, domain, anchor…"
          aria-label="Search links"
          value={searchText}
          onChange={(e) => setSearchText(e.target.value)}
        />
      </InputGroup>
      <FilterSelect
        ariaLabel="Filter by status"
        allLabel="All statuses"
        value={filters.status}
        options={STATUS_OPTIONS}
        onChange={(status) => setFilter({ status })}
        className="w-36"
      />
      <FilterSelect
        ariaLabel="Filter by domain availability"
        allLabel="All availability"
        value={filters.domainAvailability}
        options={AVAILABILITY_OPTIONS}
        onChange={(domainAvailability) => setFilter({ domainAvailability })}
        className="w-40"
      />
      <FilterSelect
        ariaLabel="Filter by placement"
        allLabel="All placements"
        value={filters.placement}
        options={PLACEMENT_OPTIONS}
        onChange={(placement) => setFilter({ placement })}
        className="w-36"
      />
      <FilterSelect
        ariaLabel="Filter by link type"
        allLabel="All types"
        value={filters.linkType}
        options={LINK_TYPE_OPTIONS}
        onChange={(linkType) => setFilter({ linkType })}
        className="w-32"
      />
      <Button
        variant="ghost"
        disabled={!hasFilters}
        onClick={resetFilters}
      >
        Reset
      </Button>
      <div className="flex items-center gap-2">
        <Switch
          id="exclude-parked"
          checked={excludeParked}
          onCheckedChange={() => toggleExcludeParked()}
        />
        <Label htmlFor="exclude-parked" className="text-sm font-normal">
          Exclude parked
        </Label>
      </div>
      <div className="ml-auto flex items-center gap-2">
        {selectedIds.length > 0 && (
          <span className="text-sm text-muted-foreground tabular-nums">
            {selectedIds.length} selected
          </span>
        )}
        <Button
          disabled={
            activeJobId == null || selectedIds.length === 0 || rechecking
          }
          onClick={() => void recheckSelected()}
        >
          {rechecking ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCwIcon data-icon="inline-start" />
          )}
          Recheck Selected
        </Button>
      </div>
    </div>
  );
}