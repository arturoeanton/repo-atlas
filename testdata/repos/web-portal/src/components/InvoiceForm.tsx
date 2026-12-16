import { useState } from "react";
import { createInvoice, InvoiceLine } from "../api/invoices";

export function InvoiceForm({ customerId }: { customerId: string }) {
  const [lines, setLines] = useState<InvoiceLine[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  async function onSubmit() {
    if (lines.length === 0) {
      setError("Agrega al menos una línea");
      return;
    }
    setSaving(true);
    try {
      await createInvoice(customerId, lines);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Error");
    } finally {
      setSaving(false);
    }
  }

  return (
    <form onSubmit={(e) => { e.preventDefault(); void onSubmit(); }}>
      {error && <p role="alert">{error}</p>}
      <button type="button" onClick={() => setLines([...lines, { sku: "", quantity: 1, unitPriceCents: 0 }])}>Agregar línea</button>
      <button type="submit" disabled={saving}>Emitir</button>
    </form>
  );
}
