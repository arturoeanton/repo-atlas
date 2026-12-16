import { API_BASE, authHeaders } from "./client";

export interface InvoiceLine {
  sku: string;
  quantity: number;
  unitPriceCents: number;
}

export interface Invoice {
  id: string;
  number: string;
  status: string;
  totalCents: number;
  taxBreakdown?: { vatCents: number; country: string };
}

export async function createInvoice(customerId: string, lines: InvoiceLine[]): Promise<Invoice> {
  const res = await fetch(`${API_BASE}/v1/invoices`, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...authHeaders() },
    body: JSON.stringify({ customerId, lines }),
  });
  if (!res.ok) {
    throw new Error(`No se pudo crear la factura: ${res.status}`);
  }
  return res.json();
}

export async function voidInvoice(id: string): Promise<Invoice> {
  const res = await fetch(`${API_BASE}/v1/invoices/${id}/void`, { method: "POST", headers: authHeaders() });
  return res.json();
}

export async function registerPayment(invoiceId: string, amountCents: number) {
  const res = await fetch(`${API_BASE}/v1/payments`, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...authHeaders() },
    body: JSON.stringify({ invoiceId, amountCents }),
  });
  return res.json();
}

export async function getPortfolio(customerId: string) {
  const res = await fetch(`${API_BASE}/v1/portfolio?customer=${customerId}`, { headers: authHeaders() });
  return res.json();
}

export function taxLabel(invoice: Invoice): string {
  return invoice.taxBreakdown ? `${invoice.taxBreakdown.country} ${invoice.taxBreakdown.vatCents}` : "—";
}
