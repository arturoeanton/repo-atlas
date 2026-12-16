import { useEffect, useState } from "react";
import { getPortfolio } from "../api/invoices";

export function Portfolio({ customerId }: { customerId: string }) {
  const [data, setData] = useState<{ risk: number } | null>(null);
  useEffect(() => {
    getPortfolio(customerId).then(setData);
  }, [customerId]);
  return <div>{data ? data.risk : "—"}</div>;
}
